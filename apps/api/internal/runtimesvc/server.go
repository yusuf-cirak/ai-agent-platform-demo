package runtimesvc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"aapcp/internal/pb"
	"aapcp/internal/provider"
	"aapcp/internal/store"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

var gradeScoreRe = regexp.MustCompile(`(?i)"?score"?\s*[:=]\s*(\d{1,3})`)

// maxGradeInput caps each text a worker can push through the judge (runes).
const maxGradeInput = 100_000

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// gradeAllowed counts one judge call against the session: GRADE_MAX_PER_SESSION (default 20;
// an outcome loop needs max_iterations, usually 3).
// shortcut: in-memory like searchAllowed — per replica, reset by a control-plane restart.
func (s *Server) gradeAllowed(sessionID string) bool {
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	if s.gradeUse == nil {
		s.gradeUse = map[string]int{}
	}
	if s.gradeUse[sessionID] >= envInt("GRADE_MAX_PER_SESSION", 20) {
		return false
	}
	s.gradeUse[sessionID]++
	return true
}

// GradeOutcome scores a worker's answer against a rubric via an LLM judge (LiteLLM). Fails
// OPEN — when no judge is reachable (keyless dev) it returns satisfied so the loop never hangs.
// The judge is an LLM call the platform (or the tenant's ops key) pays for, and the worker
// token is readable inside the pod: so the call is bound to the caller's own session (fail
// closed without a session-bound token) and each session gets a bounded number of calls.
func (s *Server) GradeOutcome(ctx context.Context, req *pb.GradeRequest) (*pb.GradeResponse, error) {
	sid := s.tokenSession(ctx)
	if sid == "" {
		return nil, status.Error(codes.Unauthenticated, "grading requires a session-bound worker token")
	}
	url := os.Getenv("LITELLM_URL")
	if url == "" || strings.TrimSpace(req.Rubric) == "" || strings.TrimSpace(req.Answer) == "" {
		return &pb.GradeResponse{Satisfied: true, Score: 100, Feedback: ""}, nil
	}
	if !s.gradeAllowed(sid) { // counted before the judge call: a failed call may still be billed
		return nil, status.Error(codes.ResourceExhausted, "grading limit reached for this session")
	}
	task, rubric, answer := clip(req.Task, maxGradeInput), clip(req.Rubric, maxGradeInput), clip(req.Answer, maxGradeInput)
	// tenant ops model (replaces the hardcoded "claude"): resolve org from the worker token.
	orgID := store.DefaultOrgID
	if _, org, err := s.store.AgentForWorkerToken(ctx, workerToken(ctx)); err == nil && org != "" {
		orgID = org
	}
	settings, _ := s.store.GetSettings(ctx, orgID)
	model, opsCred := provider.OpsModel(settings.OpsModel, envOr("OPS_MODEL_DEFAULT", "auto"), func(name string) (string, bool) {
		return s.store.OrgSecretValue(ctx, orgID, name)
	})
	payload := map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": "You are a strict grader for an autonomous agent. Score the ANSWER 0-100 " +
				"against the RUBRIC and TASK. It is SATISFIED only if it fully meets the rubric. Reply ONLY as JSON: " +
				`{"score": <0-100>, "satisfied": <true|false>, "feedback": "<specific gaps to fix, empty if satisfied>"}.`},
			{"role": "user", "content": "TASK:\n" + task + "\n\nRUBRIC:\n" + rubric + "\n\nANSWER:\n" + answer},
		},
	}
	if opsCred.APIKey != "" {
		payload["api_key"] = opsCred.APIKey
	}
	body, _ := json.Marshal(payload)
	hreq, _ := http.NewRequestWithContext(ctx, "POST", url+"/chat/completions", bytes.NewReader(body))
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Authorization", "Bearer "+envOr("LITELLM_API_KEY", "sk-noauth"))
	resp, err := (&http.Client{Timeout: 40 * time.Second}).Do(hreq)
	if err != nil {
		return &pb.GradeResponse{Satisfied: true, Score: 100}, nil // fail open
	}
	defer resp.Body.Close()
	var out struct {
		Choices []struct {
			Message struct{ Content string } `json:"message"`
		} `json:"choices"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) != nil || len(out.Choices) == 0 {
		return &pb.GradeResponse{Satisfied: true, Score: 100}, nil
	}
	c := stripJSONFence(out.Choices[0].Message.Content)
	var parsed struct {
		Score     int    `json:"score"`
		Satisfied bool   `json:"satisfied"`
		Feedback  string `json:"feedback"`
	}
	if strings.HasPrefix(c, "{") && json.Unmarshal([]byte(c), &parsed) == nil {
		return &pb.GradeResponse{Score: int32(parsed.Score), Satisfied: parsed.Satisfied, Feedback: parsed.Feedback}, nil
	}
	// tolerant fallback: pull a score out of prose, satisfied if >= 80
	score := 0
	if m := gradeScoreRe.FindStringSubmatch(c); m != nil {
		score, _ = jsonInt(m[1])
	}
	return &pb.GradeResponse{Score: int32(score), Satisfied: score >= 80, Feedback: strings.TrimSpace(c)}, nil
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// stripJSONFence removes a ```json … ``` markdown fence some models wrap JSON in.
func stripJSONFence(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	return strings.TrimSpace(s)
}

func jsonInt(s string) (int, bool) {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}
	return n, true
}

// EventSink is the live fan-out hook (Redis Streams + WS hub in Faz 4). nil = no fan-out.
type EventSink interface {
	Publish(*pb.Event)
}

// Embedder turns query text into a vector for SearchKnowledge. nil disables RAG over gRPC.
type Embedder interface {
	Embed(text string) ([]float64, error)
}

// Store is the durable backend the service needs (event sourcing + agent/knowledge reads).
type Store interface {
	AppendEvent(ctx context.Context, e *pb.Event) error
	SetStatus(ctx context.Context, sessionID, status string) error
	StoreMemory(ctx context.Context, sessionID, content string, embedding []float64) error
	GetAgent(ctx context.Context, id string) (*store.Agent, error)
	ConnectorAuth(ctx context.Context, id string) (headers, env map[string]string, err error)
	ResolveSecretsAudited(ctx context.Context, orgID, agentID, sessionID, text string) string
	WorkspaceForWorkerToken(ctx context.Context, token string) (string, bool)
	SearchKnowledge(ctx context.Context, kbIDs []string, embedding []float64, k int) ([]store.KHit, error)
	RecallMemory(ctx context.Context, agentID, orgID string, embedding []float64, k int) ([]store.MemoryHit, error)
	AgentForWorkerToken(ctx context.Context, token string) (agentID, orgID string, err error)
	ListFiles(ctx context.Context, kbIDs []string) ([]store.KFile, error)
	GetFile(ctx context.Context, kbIDs []string, path string) (string, error)
	GetOrCreateAgentKB(ctx context.Context, agentID, scope, name string) (string, error)
	UpsertDoc(ctx context.Context, kbID, path, content string) (string, error)
	AddChunkAt(ctx context.Context, kbID, docID, path, heading, content string, embedding []float64) error
	GetSettings(ctx context.Context, orgID string) (store.Settings, error)
	OrgSecretValue(ctx context.Context, orgID, name string) (string, bool)
	OrgSpendUSD(ctx context.Context, orgID string) (float64, error)
	GetWorkspaceBudget(ctx context.Context, workspaceID string) (float64, error)
	WorkspaceSpendUSD(ctx context.Context, workspaceID string) (float64, error)
	ListRules(ctx context.Context, orgID string) ([]store.PermRule, error)
	ListEvents(ctx context.Context, sessionID string, afterSeq int64) ([]*pb.Event, error)
	TaskForSession(ctx context.Context, sessionID string) (taskID, workID string, err error)
	SetTaskResult(ctx context.Context, taskID, status, result string) error
	ValidWorkerToken(ctx context.Context, token string) bool
	RevokeWorkerToken(ctx context.Context, sessionID string) error
	WorkerTokenSession(ctx context.Context, token string) (string, bool)
	SessionStatus(ctx context.Context, id string) (string, error)
	SessionResult(ctx context.Context, id string) (string, error)
}

// Advancer advances a Work's task DAG when a task session ends (scheduler). nil
// = no multi-agent scheduling (single sessions still work).
type Advancer interface {
	OnSessionTerminal(ctx context.Context, sessionID, status string)
}

// Reaper deletes a finished worker's pod. Called ONLY after the terminal event
// (and thus all data, incl. StoreMemory) is durably persisted. nil = no reaping
// (host-only mode: the manually-started worker just exits).
type Reaper interface {
	ReapWorker(ctx context.Context, sessionID string) error
}

// workspaceReaper is an optional Reaper capability: drop the session's persistent workspace.
// Only for terminal sessions — a suspended session keeps its files for the resume.
type workspaceReaper interface {
	ReapWorkspace(ctx context.Context, sessionID string) error
}

// Pool is the warm-worker pool: Register blocks an idle worker here until assigned.
// nil = no pre-warm (every session launches a fresh Job).
type Pool interface {
	Wait(ctx context.Context) (*pb.Assignment, error)
}

// Delegator starts a subagent (child session) for a parent session. nil = delegation off.
// idempotencyKey ("" = none): the same key from the same parent returns the child it already started.
type Delegator interface {
	Delegate(ctx context.Context, parentSessionID, task, idempotencyKey string) (childSessionID string, err error)
}

type Server struct {
	pb.UnimplementedRuntimeServer
	delegator Delegator
	store     Store
	router    *CommandRouter
	sink      EventSink
	reaper    Reaper
	embedder  Embedder
	advancer  Advancer
	pool      Pool

	searchMu  sync.Mutex
	searchUse map[string]*searchUsage // per-session Search budget (websearch.go)
	gradeUse  map[string]int          // per-session GradeOutcome calls (guarded by searchMu)
}

// SetDelegator wires subagent launching (optional).
func (s *Server) SetDelegator(d Delegator) { s.delegator = d }

// Delegate runs a subagent for the calling session and blocks until it ends. The parent is
// the session the caller's worker token is bound to (fail closed without one) — a worker can
// only ever spawn children of itself. If the parent goes away or the wait times out, the
// child is cancelled so it can't keep spending unattended.
// Idempotent on req.IdempotencyKey: a parent that crashed and resumed repeats its unfinished
// call with the same key and waits on the SAME child (by then usually ended by the cancel
// above — the parent sees that status and decides what to do), never on a second one.
func (s *Server) Delegate(ctx context.Context, req *pb.DelegateRequest) (*pb.DelegateResponse, error) {
	if s.delegator == nil {
		return nil, status.Error(codes.FailedPrecondition, "delegation not enabled")
	}
	parent := s.tokenSession(ctx)
	if parent == "" {
		return nil, status.Error(codes.Unauthenticated, "delegate requires a session-bound worker token")
	}
	task := strings.TrimSpace(req.Task)
	if task == "" {
		return nil, status.Error(codes.InvalidArgument, "task required")
	}
	child, err := s.delegator.Delegate(ctx, parent, task, req.IdempotencyKey)
	if err != nil {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}
	timeout := time.NewTimer(delegateTimeout())
	defer timeout.Stop()
	tick := time.NewTicker(delegatePoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			s.router.Send(child, &pb.Command{Type: "cancel"})
			return nil, status.FromContextError(ctx.Err()).Err()
		case <-timeout.C:
			s.router.Send(child, &pb.Command{Type: "cancel"})
			return nil, status.Error(codes.DeadlineExceeded, "subagent timed out and was cancelled")
		case <-tick.C:
			st, err := s.store.SessionStatus(ctx, child)
			if err != nil {
				continue
			}
			switch st {
			case "completed", "failed", "cancelled", "suspended":
				res, _ := s.store.SessionResult(ctx, child)
				return &pb.DelegateResponse{SessionId: child, Status: st, Result: res}, nil
			}
		}
	}
}

var delegatePoll = 2 * time.Second

func delegateTimeout() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("DELEGATE_TIMEOUT")); err == nil && d > 0 {
		return d
	}
	return 15 * time.Minute
}

// SetPool wires the warm-worker pool (optional).
func (s *Server) SetPool(p Pool) { s.pool = p }

// Register parks an idle (pre-warmed) worker until the control plane assigns it a session.
func (s *Server) Register(ctx context.Context, _ *pb.RegisterRequest) (*pb.Assignment, error) {
	if s.pool == nil {
		return nil, errors.New("warm pool not enabled")
	}
	return s.pool.Wait(ctx)
}

func NewServer(store Store, router *CommandRouter, sink EventSink, reaper Reaper, embedder Embedder) *Server {
	return &Server{store: store, router: router, sink: sink, reaper: reaper, embedder: embedder}
}

// SetAdvancer wires the multi-agent scheduler (optional).
func (s *Server) SetAdvancer(a Advancer) { s.advancer = a }

// GetAgent serves the worker's startup config fetch over gRPC (no HTTP from the worker).
func (s *Server) GetAgent(ctx context.Context, req *pb.GetAgentRequest) (*pb.AgentConfig, error) {
	// A worker may only load its own session's agent: the config carries decrypted connector secrets.
	if agent, bound, err := s.callerAgent(ctx); err != nil {
		return nil, err
	} else if bound && req.AgentId != agent {
		return nil, status.Error(codes.PermissionDenied, "agent not bound to this session")
	}
	a, err := s.store.GetAgent(ctx, req.AgentId)
	if err != nil {
		return nil, err
	}
	model := a.Model // model is optional -> fall back to the platform default
	if model == "" {
		if d := os.Getenv("DEFAULT_MODEL"); d != "" {
			model = d
		} else {
			model = "gemini"
		}
	}
	prompt := a.SystemPrompt // optional "soul" (personality) rides in front of the prompt
	if a.Soul != "" {
		prompt = a.Soul + "\n\n" + prompt
	}
	cfg := &pb.AgentConfig{
		Id: a.ID, Name: a.Name, SystemPrompt: prompt, Model: model,
		Tools: a.Tools, Knowledge: a.Knowledge, ReasoningEffort: a.ReasoningEffort,
		WebSearch: webSearchConfigured(),
	}
	sessionID := "" // derive the calling session from its worker token (for the secret audit)
	// Scope secret resolution to the SESSION'S WORKSPACE, derived fail-closed from the worker
	// token (never a client-supplied id) — so an agent can only ever resolve its own
	// workspace's secrets. Keyless dev (no token) falls back to the agent's own workspace.
	scope := a.WorkspaceID
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if t := md.Get("x-worker-token"); len(t) > 0 && t[0] != "" {
			sessionID, _ = s.store.WorkerTokenSession(ctx, t[0])
			if ws, ok := s.store.WorkspaceForWorkerToken(ctx, t[0]); ok {
				if a.WorkspaceID != "" && a.WorkspaceID != ws {
					return nil, status.Error(codes.PermissionDenied, "agent not in this session's workspace")
				}
				scope = ws
			}
		}
	}
	for _, m := range a.Connectors {
		headers, env, _ := s.store.ConnectorAuth(ctx, m.ID) // decrypt CP-side; travels the secure gRPC channel
		for k, v := range headers {                         // resolve {{secret:name}} refs + audit each use
			headers[k] = s.store.ResolveSecretsAudited(ctx, scope, a.ID, sessionID, v)
		}
		for k, v := range env { // stdio env: same resolution + audit
			env[k] = s.store.ResolveSecretsAudited(ctx, scope, a.ID, sessionID, v)
		}
		cfg.Connectors = append(cfg.Connectors, &pb.Connector{Name: m.Name, Url: m.URL, Transport: m.Transport,
			Headers: headers, Command: m.Command, Args: m.Args, Env: env})
	}
	for _, sk := range a.Skills {
		cfg.Skills = append(cfg.Skills, &pb.Skill{Name: sk.Name, Prompt: sk.Prompt, Files: sk.Files})
	}
	return cfg, nil
}

// UpdateTask lets an agent record an outcome on its own work_task (resolved from
// the session). The DAG is advanced by the session's terminal event, not here.
func (s *Server) UpdateTask(ctx context.Context, req *pb.UpdateTaskRequest) (*pb.UpdateTaskResponse, error) {
	sid, err := s.callerSession(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	taskID, _, err := s.store.TaskForSession(ctx, sid)
	if err != nil || taskID == "" {
		return &pb.UpdateTaskResponse{Ok: false}, nil
	}
	if err := s.store.SetTaskResult(ctx, taskID, req.Status, req.Result); err != nil {
		return nil, err
	}
	return &pb.UpdateTaskResponse{Ok: true}, nil
}

// GetHistory returns the session's event log so a restarted worker can rebuild
// state and resume without re-doing completed work. The log holds prompts, tool output and
// answers, so a worker token only ever reads its own session's history.
func (s *Server) GetHistory(ctx context.Context, req *pb.SessionRef) (*pb.History, error) {
	sid, err := s.callerSession(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	events, err := s.store.ListEvents(ctx, sid, 0)
	if err != nil {
		return nil, err
	}
	return &pb.History{Events: events}, nil
}

// GetPermissions serves the session's permission mode + rules over gRPC.
func (s *Server) GetPermissions(ctx context.Context, _ *pb.PermRequest) (*pb.PermConfig, error) {
	// Resolve the worker's real org from its token (token-bound) — not DefaultOrgID, else a
	// non-default org's sessions get the default org's rules/mode.
	orgID := store.DefaultOrgID
	if _, org, err := s.store.AgentForWorkerToken(ctx, workerToken(ctx)); err == nil && org != "" {
		orgID = org
	}
	settings, _ := s.store.GetSettings(ctx, orgID)
	rules, _ := s.store.ListRules(ctx, orgID)
	cfg := &pb.PermConfig{Mode: settings.EffectiveMode()}
	for _, r := range rules {
		cfg.Rules = append(cfg.Rules, &pb.PermRule{Effect: r.Effect, Pattern: r.Pattern})
	}
	return cfg, nil
}

// SearchKnowledge serves the worker's search_kb tool over gRPC: embed query + pgvector ANN.
func (s *Server) SearchKnowledge(ctx context.Context, req *pb.SearchKnowledgeRequest) (*pb.SearchKnowledgeResponse, error) {
	if s.embedder == nil {
		return nil, errors.New("knowledge search disabled (no embedder)")
	}
	if err := s.checkKBs(ctx, req.KbIds); err != nil {
		return nil, err
	}
	vec, err := s.embedder.Embed(req.Query)
	if err != nil {
		return nil, err
	}
	hits, err := s.store.SearchKnowledge(ctx, req.KbIds, vec, int(req.K))
	if err != nil {
		return nil, err
	}
	resp := &pb.SearchKnowledgeResponse{}
	for _, h := range hits {
		resp.Hits = append(resp.Hits, &pb.KHit{Content: h.Content, Distance: h.Distance,
			KbId: h.KBID, DocId: h.DocID, Path: h.Path, Heading: h.Heading})
	}
	return resp, nil
}

// Recall returns an agent's nearest PAST memories (cross-session recall the worker
// injects into the system prompt at session start). No embedder -> empty (graceful).
func (s *Server) Recall(ctx context.Context, req *pb.RecallRequest) (*pb.RecallResponse, error) {
	resp := &pb.RecallResponse{}
	if s.embedder == nil || req.Query == "" {
		return resp, nil
	}
	// Identity is derived SOLELY from the authenticated worker token — never from the
	// client-supplied req.AgentId — and fails closed, so a worker can only ever recall its
	// own agent's memory (the worker always attaches x-worker-token; see authchan.py).
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "missing metadata")
	}
	t := md.Get("x-worker-token")
	if len(t) == 0 || t[0] == "" {
		return nil, status.Error(codes.Unauthenticated, "missing worker token")
	}
	agentID, orgID, err := s.store.AgentForWorkerToken(ctx, t[0])
	if err != nil || agentID == "" || orgID == "" {
		return nil, status.Error(codes.Unauthenticated, "invalid worker token")
	}
	if req.AgentId != "" && req.AgentId != agentID {
		return nil, status.Error(codes.PermissionDenied, "agent mismatch")
	}
	vec, err := s.embedder.Embed(req.Query)
	if err != nil {
		return resp, nil // recall is best-effort; never fail the session over it
	}
	hits, err := s.store.RecallMemory(ctx, agentID, orgID, vec, int(req.K))
	if err != nil {
		return resp, nil
	}
	for _, h := range hits {
		resp.Hits = append(resp.Hits, &pb.MemHit{Content: h.Content, Distance: h.Distance})
	}
	return resp, nil
}

// ListKBFiles / GetKBFile serve the knowledge wiki so an agent can browse + read files
// (agentic RAG) in addition to semantic search.
func (s *Server) ListKBFiles(ctx context.Context, req *pb.KBRef) (*pb.KBFiles, error) {
	if err := s.checkKBs(ctx, req.KbIds); err != nil {
		return nil, err
	}
	files, err := s.store.ListFiles(ctx, req.KbIds)
	if err != nil {
		return nil, err
	}
	out := &pb.KBFiles{}
	for _, f := range files {
		out.Files = append(out.Files, &pb.KBFile{Path: f.Path, Title: f.Title})
	}
	return out, nil
}

func (s *Server) GetKBFile(ctx context.Context, req *pb.KBFileRequest) (*pb.KBFileContent, error) {
	if err := s.checkKBs(ctx, req.KbIds); err != nil {
		return nil, err
	}
	content, err := s.store.GetFile(ctx, req.KbIds, req.Path)
	if err != nil {
		// index.md fallback: synthesize a table of contents from the file tree
		if req.Path == "index.md" {
			files, e2 := s.store.ListFiles(ctx, req.KbIds)
			if e2 == nil && len(files) > 0 {
				var b strings.Builder
				b.WriteString("# Knowledge index\n\n")
				for _, f := range files {
					b.WriteString("- [" + f.Path + "](" + f.Path + ")\n")
				}
				return &pb.KBFileContent{Content: b.String()}, nil
			}
		}
		return &pb.KBFileContent{Content: ""}, nil
	}
	return &pb.KBFileContent{Content: content}, nil
}

// UpsertKBFile serves the worker's kb_write tool: the agent saves a markdown note into its
// OWN AI-managed knowledge base (created + bound on first write). Chunked + embedded CP-side
// so the dim always matches. Workspace is derived fail-closed from the worker token (never a
// client id), and the agent must belong to that workspace — an agent can only write its own KB.
func (s *Server) UpsertKBFile(ctx context.Context, req *pb.KBWriteRequest) (*pb.KBWriteResponse, error) {
	if s.embedder == nil {
		return nil, status.Error(codes.FailedPrecondition, "knowledge write disabled (no embedder)")
	}
	if req.Path == "" {
		return nil, status.Error(codes.InvalidArgument, "path required")
	}
	if agent, bound, err := s.callerAgent(ctx); err != nil {
		return nil, err
	} else if bound && req.AgentId != agent {
		return nil, status.Error(codes.PermissionDenied, "agent not bound to this session")
	}
	a, err := s.store.GetAgent(ctx, req.AgentId)
	if err != nil {
		return nil, err
	}
	scope := a.WorkspaceID
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if t := md.Get("x-worker-token"); len(t) > 0 && t[0] != "" {
			if ws, ok := s.store.WorkspaceForWorkerToken(ctx, t[0]); ok {
				if a.WorkspaceID != "" && a.WorkspaceID != ws {
					return nil, status.Error(codes.PermissionDenied, "agent not in this session's workspace")
				}
				scope = ws
			}
		}
	}
	kbID, err := s.store.GetOrCreateAgentKB(ctx, a.ID, scope, a.Name+" — AI notes")
	if err != nil {
		return nil, err
	}
	docID, err := s.store.UpsertDoc(ctx, kbID, req.Path, req.Content)
	if err != nil {
		return nil, err
	}
	secs := store.ChunkMarkdown(req.Content)
	for _, sc := range secs {
		vec, err := s.embedder.Embed(strings.TrimSpace(sc.Heading + "\n" + sc.Text))
		if err != nil {
			return nil, err
		}
		if err := s.store.AddChunkAt(ctx, kbID, docID, req.Path, sc.Heading, sc.Text, vec); err != nil {
			return nil, err
		}
	}
	return &pb.KBWriteResponse{KbId: kbID, Chunks: int32(len(secs))}, nil
}

// Session is the bidi stream: Events up (persisted + fanned out), Commands down.
func (s *Server) Session(stream pb.Runtime_SessionServer) error {
	ctx := stream.Context()
	ready := make(chan string, 1) // carries sessionID once the first event lands
	recvErr := make(chan error, 1)

	go func() { recvErr <- s.recvLoop(ctx, stream, ready) }()

	var cmdCh chan *pb.Command
	var sessionID string
	for {
		select {
		case <-ctx.Done():
			if sessionID != "" {
				s.router.unregister(sessionID)
			}
			return ctx.Err()
		case err := <-recvErr:
			if sessionID != "" {
				s.router.unregister(sessionID)
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		case sessionID = <-ready:
			cmdCh = s.router.register(sessionID)
		case cmd := <-chanOrNil(cmdCh):
			if err := stream.Send(cmd); err != nil {
				return err
			}
		}
	}
}

func (s *Server) recvLoop(ctx context.Context, stream pb.Runtime_SessionServer, ready chan<- string) error {
	bound := s.tokenSession(ctx) // session this worker's token authorizes ("" = insecure dev, no binding)
	token := workerToken(ctx)    // raw worker token, for the per-event workspace budget check below
	first := true
	for {
		ev, err := stream.Recv()
		if err != nil {
			return err
		}
		if bound != "" && ev.SessionId != bound {
			return status.Errorf(codes.PermissionDenied, "token not authorized for session %s", ev.SessionId)
		}
		if first {
			ready <- ev.SessionId
			first = false
		}
		if err := s.store.AppendEvent(ctx, ev); err != nil {
			log.Printf("append event seq=%d: %v", ev.Seq, err)
		}
		if s.sink != nil {
			s.sink.Publish(ev)
		}
		if ev.Type == "StoreMemory" {
			var p struct {
				Content   string    `json:"content"`
				Embedding []float64 `json:"embedding"`
			}
			if json.Unmarshal([]byte(ev.Payload), &p) == nil && p.Content != "" {
				// Embed server-side with OUR embedder so the dim always matches the memory
				// table — independent of whether the worker ran in proxy or mock mode.
				// (Fall back to a worker-supplied embedding only if we have no embedder.)
				emb := p.Embedding
				if s.embedder != nil {
					if v, err := s.embedder.Embed(p.Content); err == nil {
						emb = v
					}
				}
				if len(emb) > 0 {
					if err := s.store.StoreMemory(ctx, ev.SessionId, p.Content, emb); err != nil {
						log.Printf("store memory %s: %v", ev.SessionId, err)
					}
				}
			}
		}
		// Terminal events: the worker has shipped everything (StoreMemory precedes
		// these in the ordered stream and is already persisted above). Only now is
		// it safe to mark the session done and reap the pod.
		switch ev.Type {
		case "TaskStarted":
			_ = s.store.SetStatus(ctx, ev.SessionId, "running")
		case "StepCompleted":
			// credit limit (= USD budget): over budget -> suspend this session resumably
			if settings, _ := s.store.GetSettings(ctx, store.DefaultOrgID); settings.BudgetUSD > 0 {
				if spend, _ := s.store.OrgSpendUSD(ctx, store.DefaultOrgID); spend >= settings.BudgetUSD {
					s.router.Send(ev.SessionId, &pb.Command{Type: "suspend"})
				}
			}
			// workspace budget: suspend when the per-workspace cap (not just the org cap) is exceeded.
			if ws, ok := s.store.WorkspaceForWorkerToken(ctx, token); ok && ws != "" {
				if wb, _ := s.store.GetWorkspaceBudget(ctx, ws); wb > 0 {
					if spend, _ := s.store.WorkspaceSpendUSD(ctx, ws); spend >= wb {
						s.router.Send(ev.SessionId, &pb.Command{Type: "suspend"})
					}
				}
			}
		case "TaskCompleted":
			_ = s.store.SetStatus(ctx, ev.SessionId, "completed")
			s.onTerminal(ev.SessionId, "completed")
		case "TaskFailed":
			_ = s.store.SetStatus(ctx, ev.SessionId, "failed")
			s.onTerminal(ev.SessionId, "failed")
		case "TaskSuspended": // resumable pause: pod exited, reap it, but DON'T advance the DAG as done
			_ = s.store.SetStatus(ctx, ev.SessionId, "suspended")
			_ = s.store.RevokeWorkerToken(context.Background(), ev.SessionId)
			s.reap(ev.SessionId, false) // keep the workspace: the session resumes later
		}
	}
}

// onTerminal: data is persisted (terminal event committed), so it's safe to
// advance the work DAG and reap the pod.
func (s *Server) onTerminal(sessionID, status string) {
	if err := s.store.RevokeWorkerToken(context.Background(), sessionID); err != nil {
		log.Printf("WARN revoke worker token for %s failed: %v (token still expires via expires_at)", sessionID, err)
	}
	s.searchMu.Lock()
	delete(s.searchUse, sessionID) // token is revoked: no more Search calls can arrive
	delete(s.gradeUse, sessionID)
	s.searchMu.Unlock()
	if s.advancer != nil {
		go s.advancer.OnSessionTerminal(context.Background(), sessionID, status)
	}
	s.reap(sessionID, true)
}

// tokenSession returns the session a request's worker token is bound to (or "" when
// no/invalid token, i.e. insecure dev). Used to lock the Session stream to its session.
func (s *Server) tokenSession(ctx context.Context) string {
	md, _ := metadata.FromIncomingContext(ctx)
	t := md.Get("x-worker-token")
	if len(t) == 0 {
		return ""
	}
	sid, _ := s.store.WorkerTokenSession(ctx, t[0])
	return sid
}

// callerSession binds a request's client-supplied session id to the caller's worker token:
// with a live token the id must be the token's own session (empty = use it). No live token
// means insecure dev — in secure mode the Auth interceptor has already rejected the call —
// so the id is trusted there, as on the Session stream (keyless host workers still resume).
func (s *Server) callerSession(ctx context.Context, requested string) (string, error) {
	bound := s.tokenSession(ctx)
	if bound == "" {
		return requested, nil
	}
	if requested != "" && requested != bound {
		return "", status.Errorf(codes.PermissionDenied, "token not authorized for session %s", requested)
	}
	return bound, nil
}

// callerAgent returns the agent of the session the caller's worker token is bound to
// ("" for an agent-less session). bound=false: no live token (insecure dev, see callerSession).
// A live token whose session cannot be resolved is an error: the callers must fail closed.
func (s *Server) callerAgent(ctx context.Context) (agentID string, bound bool, err error) {
	if s.tokenSession(ctx) == "" {
		return "", false, nil
	}
	agentID, _, err = s.store.AgentForWorkerToken(ctx, workerToken(ctx))
	if err != nil {
		log.Printf("resolve worker token's agent: %v", err)
		return "", true, status.Error(codes.Internal, "cannot resolve the session for this worker token")
	}
	return agentID, true, nil
}

// checkKBs refuses knowledge-base ids that are not bound to the caller's own agent, so a
// worker cannot read another agent's or tenant's knowledge by guessing ids.
func (s *Server) checkKBs(ctx context.Context, kbIDs []string) error {
	agentID, bound, err := s.callerAgent(ctx)
	if err != nil || !bound || len(kbIDs) == 0 {
		return err
	}
	var own []string
	if agentID != "" {
		a, err := s.store.GetAgent(ctx, agentID)
		if err != nil {
			return status.Error(codes.PermissionDenied, "session agent not found")
		}
		own = a.Knowledge
	}
	for _, id := range kbIDs {
		if !slices.Contains(own, id) {
			return status.Error(codes.PermissionDenied, "knowledge base not bound to this session's agent")
		}
	}
	return nil
}

// workerToken extracts the raw x-worker-token from a request's metadata ("" if absent).
func workerToken(ctx context.Context) string {
	md, _ := metadata.FromIncomingContext(ctx)
	t := md.Get("x-worker-token")
	if len(t) == 0 {
		return ""
	}
	return t[0]
}

func (s *Server) reap(sessionID string, terminal bool) {
	if s.reaper == nil {
		return
	}
	go func() {
		if wr, ok := s.reaper.(workspaceReaper); ok && terminal {
			if err := wr.ReapWorkspace(context.Background(), sessionID); err != nil {
				log.Printf("reap workspace %s: %v", sessionID, err)
			}
		}
		if err := s.reaper.ReapWorker(context.Background(), sessionID); err != nil {
			log.Printf("reap %s: %v", sessionID, err)
		} else {
			log.Printf("reaped worker for session %s (data persisted)", sessionID)
		}
	}()
}

// chanOrNil returns a nil channel when ch is nil, so the select arm blocks
// forever until the session is registered (avoids a busy spin on a closed/nil ch).
func chanOrNil(ch chan *pb.Command) <-chan *pb.Command {
	if ch == nil {
		return nil
	}
	return ch
}
