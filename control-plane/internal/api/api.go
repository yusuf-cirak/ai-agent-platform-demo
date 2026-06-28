// Package api serves the REST surface (session create + event replay).
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"aapcp/internal/k8s"
	"aapcp/internal/pb"
	"aapcp/internal/store"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	oteltrace "go.opentelemetry.io/otel/trace"
)

type Store interface {
	CreateSession(ctx context.Context, workID, task, agentID string) (string, error)
	IssueWorkerToken(ctx context.Context, loopID, podID, sessionID string) (string, error)
	SetSessionTrace(ctx context.Context, sessionID, traceID string) error
	GetSessionMeta(ctx context.Context, id string) (workID, agentID, task, status string, err error)
	SetStatus(ctx context.Context, sessionID, status string) error
	OrgSpendUSD(ctx context.Context, orgID string) (float64, error)
	SuspendedSessions(ctx context.Context, orgID string) ([]string, error)
	ListEvents(ctx context.Context, sessionID string, afterSeq int64) ([]*pb.Event, error)
	SearchMemory(ctx context.Context, embedding []float64, k int) ([]store.MemoryHit, error)
	// agents
	CreateAgent(ctx context.Context, orgID string, in store.AgentInput) (string, error)
	ListAgents(ctx context.Context, orgID string) ([]store.Agent, error)
	GetAgent(ctx context.Context, id string) (*store.Agent, error)
	UpdateAgent(ctx context.Context, id string, in store.AgentInput) error
	DeleteAgent(ctx context.Context, id string) error
	CreateGroup(ctx context.Context, orgID, name, color string) (string, error)
	ListGroups(ctx context.Context, orgID string) ([]store.AgentGroup, error)
	DeleteGroup(ctx context.Context, id string) error
	SetAgentTools(ctx context.Context, agentID string, toolKeys []string) error
	SetAgentKnowledge(ctx context.Context, agentID string, kbIDs []string) error
	// knowledge
	CreateKB(ctx context.Context, orgID, name string) (string, error)
	ListKBs(ctx context.Context, orgID string) ([]store.KB, error)
	CreateDoc(ctx context.Context, kbID, title, source string) (string, error)
	AddChunk(ctx context.Context, kbID, docID, content string, embedding []float64) error
	SearchKnowledge(ctx context.Context, kbIDs []string, embedding []float64, k int) ([]store.KHit, error)
	// knowledge wiki (markdown files)
	UpsertDoc(ctx context.Context, kbID, path, content string) (string, error)
	AddChunkAt(ctx context.Context, kbID, docID, path, heading, content string, embedding []float64) error
	ListFiles(ctx context.Context, kbIDs []string) ([]store.KFile, error)
	GetFile(ctx context.Context, kbIDs []string, path string) (string, error)
	DeleteFile(ctx context.Context, kbID, path string) error
	ListSessionsEnriched(ctx context.Context, orgID string, limit int) ([]store.SessionRow, error)
	// mcp
	CreateMCPServer(ctx context.Context, orgID, name, url, transport string) (string, error)
	ListMCPServers(ctx context.Context, orgID string) ([]store.MCPServer, error)
	SetAgentMCP(ctx context.Context, agentID string, mcpIDs []string) error
	// skills
	CreateSkill(ctx context.Context, orgID, name, prompt string, scripts map[string]string, isSystem bool) (string, error)
	ListSkills(ctx context.Context, orgID string) ([]store.Skill, error)
	DeleteSkill(ctx context.Context, id string) error
	SetAgentSkills(ctx context.Context, agentID string, skillIDs []string) error
	// works (multi-agent DAG)
	CreateLoop(ctx context.Context, orgID, goal string) (string, error)
	CreateTask(ctx context.Context, workID, agentID, title string, dependsOn []string) (string, error)
	GetLoop(ctx context.Context, workID string) (*store.Loop, error)
	LoopGraph(ctx context.Context, workID string) (*store.LoopGraph, error)
	ForkLoop(ctx context.Context, workID string) (string, error)
	// governance
	GetSettings(ctx context.Context, orgID string) (store.Settings, error)
	SetSettings(ctx context.Context, orgID string, budget float64, gateAll bool, mode, loopPrompt string) error
	ListRules(ctx context.Context, orgID string) ([]store.PermRule, error)
	CreateRule(ctx context.Context, orgID, effect, pattern string) (string, error)
	DeleteRule(ctx context.Context, id string) error
}

// Scheduler starts a Work's task DAG. nil disables multi-agent runs.
type Scheduler interface {
	StartLoop(ctx context.Context, workID string) error
}

// Launcher spins up the per-session worker (k8s Job). nil = host-only mode
// (worker started manually), which keeps local dev/tests simple.
type Launcher interface {
	LaunchWorker(ctx context.Context, spec k8s.LaunchSpec) (string, error)
}

// Embedder turns a search query into a vector. nil disables /memory/search.
type Embedder interface {
	Embed(text string) ([]float64, error)
}

// Pool assigns a session to a pre-warmed worker (nil = always launch a fresh Job).
type Pool interface {
	Assign(a *pb.Assignment) bool
}

type API struct {
	store     Store
	launcher  Launcher
	embedder  Embedder
	scheduler Scheduler
	pool      Pool
}

func New(store Store) *API { return &API{store: store} }

func (a *API) WithLauncher(l Launcher) *API   { a.launcher = l; return a }
func (a *API) WithEmbedder(e Embedder) *API   { a.embedder = e; return a }
func (a *API) WithScheduler(s Scheduler) *API { a.scheduler = s; return a }
func (a *API) WithPool(p Pool) *API           { a.pool = p; return a }

func (a *API) Routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sessions", a.createSession)
	mux.HandleFunc("GET /sessions/{id}/events", a.listEvents)
	mux.HandleFunc("POST /sessions/{id}/resume", a.resumeSession)
	mux.HandleFunc("POST /memory/search", a.searchMemory)
	mux.HandleFunc("GET /agents", a.listAgents)
	mux.HandleFunc("POST /agents", a.createAgent)
	mux.HandleFunc("GET /agents/{id}", a.getAgent)
	mux.HandleFunc("PUT /agents/{id}", a.updateAgent)
	mux.HandleFunc("DELETE /agents/{id}", a.deleteAgent)
	mux.HandleFunc("GET /groups", a.listGroups)
	mux.HandleFunc("POST /groups", a.createGroup)
	mux.HandleFunc("DELETE /groups/{id}", a.deleteGroup)
	mux.HandleFunc("GET /kb", a.listKBs)
	mux.HandleFunc("POST /kb", a.createKB)
	mux.HandleFunc("POST /kb/{id}/docs", a.ingestDoc)
	mux.HandleFunc("GET /kb/{id}/files", a.listFilesAPI)
	mux.HandleFunc("POST /kb/{id}/files", a.upsertFile)
	mux.HandleFunc("POST /kb/{id}/upload", a.uploadFiles)
	mux.HandleFunc("GET /kb/{id}/file", a.getFileAPI)
	mux.HandleFunc("DELETE /kb/{id}/file", a.deleteFileAPI)
	mux.HandleFunc("POST /kb/search", a.searchKB)
	mux.HandleFunc("GET /mcp", a.listMCP)
	mux.HandleFunc("POST /mcp", a.createMCP)
	mux.HandleFunc("GET /skills", a.listSkills)
	mux.HandleFunc("POST /skills", a.createSkill)
	mux.HandleFunc("DELETE /skills/{id}", a.deleteSkill)
	mux.HandleFunc("POST /loops", a.createWork)
	mux.HandleFunc("GET /loops/{id}", a.getWork)
	mux.HandleFunc("GET /loops/{id}/graph", a.workGraph)
	mux.HandleFunc("POST /loops/{id}/tasks", a.createTask)
	mux.HandleFunc("POST /loops/{id}/start", a.startWork)
	mux.HandleFunc("POST /loops/{id}/fork", a.forkWork)
	mux.HandleFunc("GET /governance", a.getGovernance)
	mux.HandleFunc("PUT /governance", a.setGovernance)
	mux.HandleFunc("POST /permission_rules", a.createRule)
	mux.HandleFunc("DELETE /permission_rules/{id}", a.deleteRule)
	mux.HandleFunc("POST /report", a.report)
	mux.HandleFunc("GET /dashboard", a.dashboard)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	return mux
}

func (a *API) createSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		WorkID  string `json:"work_id"`
		Task    string `json:"task"`
		AgentID string `json:"agent_id"`
		Chat    bool   `json:"chat"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Task == "" {
		http.Error(w, "task required", http.StatusBadRequest)
		return
	}
	if body.WorkID == "" {
		body.WorkID = "w-" + body.Task
	}
	// Governance: block over-budget, force approval when policy says gate_all.
	settings, _ := a.store.GetSettings(r.Context(), store.DefaultOrgID)
	if settings.BudgetUSD > 0 && a.orgSpend(r.Context()) >= settings.BudgetUSD {
		http.Error(w, "org budget exceeded", http.StatusPaymentRequired)
		return
	}
	id, err := a.store.CreateSession(r.Context(), body.WorkID, body.Task, body.AgentID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	resp := map[string]string{"session_id": id, "work_id": body.WorkID}
	// Distributed tracing: capture the request's trace context so the worker's session
	// span joins it, and store the trace id for a UI deep-link.
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(r.Context(), carrier)
	traceparent := carrier["traceparent"]
	if tid := oteltrace.SpanContextFromContext(r.Context()).TraceID(); tid.IsValid() {
		_ = a.store.SetSessionTrace(r.Context(), id, tid.String())
	}
	// Per-pod auth token (loop_id-pod_id-...), validated on every worker request.
	token, _ := a.store.IssueWorkerToken(r.Context(), body.WorkID, id, id)
	// Prefer a pre-warmed worker (no cold start); fall back to launching a fresh Job.
	asg := &pb.Assignment{SessionId: id, Task: body.Task, AgentId: body.AgentID,
		Chat: body.Chat, Gate: settings.GateAll, LoopPrompt: settings.EffectiveLoopPrompt(), Token: token, Traceparent: traceparent}
	switch {
	case a.pool != nil && a.pool.Assign(asg):
		resp["worker"] = "pool"
	case a.launcher != nil:
		job, err := a.launcher.LaunchWorker(r.Context(), k8s.LaunchSpec{
			SessionID: id, WorkID: body.WorkID, Task: body.Task, AgentID: body.AgentID,
			Chat: body.Chat, Gate: settings.GateAll, LoopPrompt: settings.EffectiveLoopPrompt(), Token: token, Traceparent: traceparent})
		if err != nil {
			http.Error(w, "launch worker: "+err.Error(), http.StatusInternalServerError)
			return
		}
		resp["job"] = job
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (a *API) listEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	events, err := a.store.ListEvents(r.Context(), id, after)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	out := make([]map[string]any, 0, len(events))
	for _, e := range events {
		var payload any
		_ = json.Unmarshal([]byte(e.Payload), &payload)
		out = append(out, map[string]any{"seq": e.Seq, "type": e.Type, "payload": payload, "ts": e.Ts})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) searchMemory(w http.ResponseWriter, r *http.Request) {
	if a.embedder == nil {
		http.Error(w, "memory search disabled (no embedder)", http.StatusServiceUnavailable)
		return
	}
	var body struct {
		Query string `json:"query"`
		K     int    `json:"k"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Query == "" {
		http.Error(w, "query required", http.StatusBadRequest)
		return
	}
	vec, err := a.embedder.Embed(body.Query)
	if err != nil {
		http.Error(w, "embed: "+err.Error(), http.StatusInternalServerError)
		return
	}
	hits, err := a.store.SearchMemory(r.Context(), vec, body.K)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, hits)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
