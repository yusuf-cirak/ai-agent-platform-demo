// Package api serves the REST surface (session create + event replay).
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"aapcp/internal/auth"
	"aapcp/internal/k8s"
	"aapcp/internal/pb"
	"aapcp/internal/planner"
	"aapcp/internal/provider"
	"aapcp/internal/store"
	"aapcp/internal/ws"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	oteltrace "go.opentelemetry.io/otel/trace"
)

type Store interface {
	// auth / tenancy
	Signup(ctx context.Context, email, password, name string) (string, error)
	Login(ctx context.Context, email, password string) (string, error)
	GetUser(ctx context.Context, id string) (store.User, error)
	CreateAuthSession(ctx context.Context, userID string) (string, error)
	UserForSession(ctx context.Context, sessionID string) (string, bool)
	DeleteAuthSession(ctx context.Context, sessionID string) error
	MembershipsForUser(ctx context.Context, userID string) ([]store.Membership, error)
	RoleForWorkspace(ctx context.Context, userID, workspaceID string) (string, bool)
	WorkspaceOrg(ctx context.Context, workspaceID string) (string, error)
	CreateWorkspace(ctx context.Context, orgID, name, creatorUserID string) (string, error)
	ListWorkspaces(ctx context.Context, orgID string) ([]store.Workspace, error)
	ListWorkspaceMembers(ctx context.Context, workspaceID string) ([]store.WorkspaceMember, error)
	AddMember(ctx context.Context, orgID, workspaceID, email, role string) error
	RemoveMember(ctx context.Context, workspaceID, userID string) error

	CreateSession(ctx context.Context, workID, task, agentID string) (string, error)
	CreateChildSession(ctx context.Context, parentID, task, key string, maxDepth, maxChildren int) (string, error)
	ChildByDelegateKey(ctx context.Context, parentID, key string) (string, bool)
	IssueWorkerToken(ctx context.Context, loopID, podID, sessionID string) (string, error)
	SetSessionTrace(ctx context.Context, sessionID, traceID string) error
	GetSessionMeta(ctx context.Context, id string) (workID, agentID, task, status string, err error)
	SetStatus(ctx context.Context, sessionID, status string) error
	OrgSpendUSD(ctx context.Context, orgID string) (float64, error)
	GetWorkspaceBudget(ctx context.Context, workspaceID string) (float64, error)
	WorkspaceSpendUSD(ctx context.Context, workspaceID string) (float64, error)
	SetWorkspaceBudget(ctx context.Context, workspaceID string, usd float64) error
	SessionWorkspace(ctx context.Context, id string) (string, error)
	SessionOrg(ctx context.Context, id string) (string, error)
	SuspendedSessions(ctx context.Context, orgID string) ([]string, error)
	ListEvents(ctx context.Context, sessionID string, afterSeq int64) ([]*pb.Event, error)
	SearchMemory(ctx context.Context, orgID string, embedding []float64, k int) ([]store.MemoryHit, error)
	Search(ctx context.Context, workspaceID, q string) ([]store.SearchHit, error)
	// agents
	CreateAgent(ctx context.Context, orgID string, in store.AgentInput) (string, error)
	ListAgents(ctx context.Context, orgID string) ([]store.Agent, error)
	GetAgent(ctx context.Context, id string) (*store.Agent, error)
	UpdateAgent(ctx context.Context, id string, in store.AgentInput) error
	DeleteAgent(ctx context.Context, id string) error
	CreateGroup(ctx context.Context, orgID, name, color string) (string, error)
	ListGroups(ctx context.Context, orgID string) ([]store.AgentGroup, error)
	DeleteGroup(ctx context.Context, id, workspaceID string) (bool, error)
	AddFeedback(ctx context.Context, sessionID string, rating int, comment string) error
	FeedbackByAgent(ctx context.Context, orgID string) ([]store.AgentFeedback, error)
	CreateEvalCase(ctx context.Context, orgID, agentID, task, rubric string) (string, error)
	ListEvalCases(ctx context.Context, orgID string) ([]store.EvalCase, error)
	DeleteEvalCase(ctx context.Context, id, workspaceID string) (bool, error)
	CreateEvalRun(ctx context.Context, caseID, sessionID string) (string, error)
	ListEvalRuns(ctx context.Context, orgID string) ([]store.EvalRun, error)
	UnscoredCompleted(ctx context.Context, orgID string) ([]store.PendingEval, error)
	ScoreEvalRun(ctx context.Context, runID string, score int, verdict string) error
	CreateTrigger(ctx context.Context, orgID, agentID, name, kind, spec, taskTemplate, secret string, nextRun time.Time) (string, error)
	ListTriggers(ctx context.Context, orgID string) ([]store.Trigger, error)
	DeleteTrigger(ctx context.Context, id, workspaceID string) (bool, error)
	SetTriggerEnabled(ctx context.Context, id, workspaceID string, enabled bool, nextRun time.Time) (bool, error)
	TriggerBySecret(ctx context.Context, secret string) (agentID, taskTemplate string, ok bool)
	SetAgentTools(ctx context.Context, agentID string, toolKeys []string) error
	SetAgentKnowledge(ctx context.Context, agentID string, kbIDs []string) error
	// knowledge
	CreateKB(ctx context.Context, orgID, name string) (string, error)
	ListKBs(ctx context.Context, orgID string) ([]store.KB, error)
	DeleteKB(ctx context.Context, id, workspaceScope string) error
	KBWorkspace(ctx context.Context, id string) (string, error)
	CreateDoc(ctx context.Context, kbID, title, source string) (string, error)
	AddChunk(ctx context.Context, kbID, docID, content string, embedding []float64) error
	SearchKnowledge(ctx context.Context, kbIDs []string, embedding []float64, k int) ([]store.KHit, error)
	// knowledge wiki (markdown files)
	UpsertDoc(ctx context.Context, kbID, path, content string) (string, error)
	AddChunkAt(ctx context.Context, kbID, docID, path, heading, content string, embedding []float64) error
	ListFiles(ctx context.Context, kbIDs []string) ([]store.KFile, error)
	FileContents(ctx context.Context, kbID string) ([]store.KFileContent, error)
	GetFile(ctx context.Context, kbIDs []string, path string) (string, error)
	DeleteFile(ctx context.Context, kbID, path string) error
	ListSessionsEnriched(ctx context.Context, orgID string, limit int) ([]store.SessionRow, error)
	PendingApprovals(ctx context.Context, scope string) ([]store.PendingApproval, error)
	// connectors
	CreateConnector(ctx context.Context, orgID, name, url, transport string, headers, env map[string]string, command string, args []string) (string, error)
	ConnectorAuth(ctx context.Context, id string) (headers, env map[string]string, err error)
	ResolveSecretsAudited(ctx context.Context, orgID, agentID, sessionID, text string) string
	SetTriggerCursor(ctx context.Context, id, cursor string) error
	CreateSecret(ctx context.Context, orgID, name, kind, value string) (string, error)
	GetSecretValue(ctx context.Context, scope, name string) (string, bool)
	CreateOrgSecret(ctx context.Context, orgID, name, kind, value string) (string, error)
	OrgSecretValue(ctx context.Context, orgID, name string) (string, bool)
	OrgSecretStatus(ctx context.Context, orgID, name string) (configured, verified bool)
	SetOrgSecretVerified(ctx context.Context, orgID, name string, ok bool) error
	DeleteOrgSecretByName(ctx context.Context, orgID, name string) error
	ListSecrets(ctx context.Context, orgID string) ([]store.Secret, error)
	DeleteSecret(ctx context.Context, id, workspaceID string) (bool, error)
	DeleteSecretByName(ctx context.Context, orgID, name string) error
	SecretAccessLog(ctx context.Context, orgID, name string, limit int) ([]store.SecretAccess, error)
	ExchangeAndStore(ctx context.Context, orgID, provider, code string) error
	ListOAuthConnections(ctx context.Context, orgID string) ([]store.OAuthConnection, error)
	DeleteOAuthConnection(ctx context.Context, orgID, provider string) error
	ListConnectors(ctx context.Context, orgID string) ([]store.Connector, error)
	SetAgentConnectors(ctx context.Context, agentID string, connectorIDs []string) error
	// skills
	CreateSkill(ctx context.Context, orgID, name, prompt string, isSystem bool) (string, error)
	CreateSkillFull(ctx context.Context, scope, name, prompt string, files map[string]string, slug, origin string) (string, error)
	ListSkills(ctx context.Context, orgID string) ([]store.Skill, error)
	DeleteSkill(ctx context.Context, id, workspaceID string) (bool, error)
	SetAgentSkills(ctx context.Context, agentID string, skillIDs []string) error
	CreateChatAgent(ctx context.Context, scope, model string) (string, error)
	// works (multi-agent DAG)
	CreateLoop(ctx context.Context, orgID, goal string) (string, error)
	CreateTask(ctx context.Context, workID, agentID, title string, dependsOn []string) (string, error)
	GetLoop(ctx context.Context, workID string) (*store.Loop, error)
	LoopGraph(ctx context.Context, workID string) (*store.LoopGraph, error)
	LoopTaskIDs(ctx context.Context, workID string) ([]string, error)
	AgentReports(ctx context.Context, orgID string) ([]store.AgentReport, error)
	LoopReports(ctx context.Context, orgID string) ([]store.LoopReport, error)
	LoopDetail(ctx context.Context, workID string) ([]store.LoopTask, error)
	TokenTimeseries(ctx context.Context, orgID string, days int) ([]store.DayPoint, error)
	ForkLoop(ctx context.Context, workID string) (string, error)
	SetLoopStatus(ctx context.Context, workID, status string) error
	ReplacePendingTasks(ctx context.Context, workID string, tasks []store.NewTask) error
	RollbackTask(ctx context.Context, workID, taskID string) (resetIDs, cancelledSessions []string, err error)
	// governance
	GetSettings(ctx context.Context, orgID string) (store.Settings, error)
	SetSettings(ctx context.Context, orgID string, budget float64, gateAll bool, mode, loopPrompt string, maxWorkers, maxLoops int, opsModel string) error
	GetSystemLimits(ctx context.Context) (store.SystemLimits, error)
	SetSystemLimits(ctx context.Context, maxWorkers, maxLoops int) error
	OrgActiveSessions(ctx context.Context, orgID string) (int, error)
	ActiveSessions(ctx context.Context) (int, error)
	OrgActiveLoops(ctx context.Context, orgID string) (int, error)
	ActiveLoops(ctx context.Context) (int, error)
	ListRules(ctx context.Context, orgID string) ([]store.PermRule, error)
	CreateRule(ctx context.Context, orgID, effect, pattern string) (string, error)
	DeleteRule(ctx context.Context, id, orgID string) (bool, error)
}

// Scheduler starts a Work's task DAG. nil disables multi-agent runs.
type Scheduler interface {
	StartLoop(ctx context.Context, workID string) error
}

// Launcher spins up the per-session worker (k8s Job). nil = host-only mode
// (worker started manually), which keeps local dev/tests simple.
type Launcher interface {
	LaunchWorker(ctx context.Context, spec k8s.LaunchSpec) (string, error)
	ReapWorker(ctx context.Context, sessionID string) error
}

// Embedder turns a search query into a vector. nil disables /memory/search.
type Embedder interface {
	Embed(text string) ([]float64, error)
}

// Pool assigns a session to a pre-warmed worker (nil = always launch a fresh Job).
type Pool interface {
	Assign(a *pb.Assignment) bool
}

// Commands delivers a command to a session's worker, holding it until the worker connects.
// nil = files cannot be attached to the first message of a session.
type Commands interface {
	SendWhenReady(sessionID string, cmd *pb.Command)
}

type API struct {
	store     Store
	launcher  Launcher
	embedder  Embedder
	scheduler Scheduler
	pool      Pool
	commands  Commands
	planChat  planner.ChatFn        // planner LLM seam; nil -> built from LITELLM_URL per request
	secretGet provider.SecretGetter // BYOK secret lookup seam; nil -> a.store.GetSecretValue
}

func New(store Store) *API { return &API{store: store} }

// resolveModelCred resolves the credential a launching session must carry for model, scoped to
// the TENANT (org). BYOK models with no tenant key fail closed (provider.ErrMissingKey).
func (a *API) resolveModelCred(ctx context.Context, model, orgID string) (provider.ModelCredential, error) {
	get := a.secretGet
	if get == nil {
		get = a.store.OrgSecretValue
	}
	return provider.Resolve(ctx, model, orgID, get)
}

func (a *API) WithLauncher(l Launcher) *API   { a.launcher = l; return a }
func (a *API) WithEmbedder(e Embedder) *API   { a.embedder = e; return a }
func (a *API) WithScheduler(s Scheduler) *API { a.scheduler = s; return a }
func (a *API) WithPool(p Pool) *API           { a.pool = p; return a }
func (a *API) WithCommands(c Commands) *API   { a.commands = c; return a }

// WithPlanChat overrides the planner LLM seam (tests inject a fake).
func (a *API) WithPlanChat(fn planner.ChatFn) *API { a.planChat = fn; return a }

// p prefixes a "VERB /path" product route with /api. Product routes are browser-
// authenticated API; /api/control-plane/* is reserved for the internal worker-exchange
// HTTP surface (today worker<->api is gRPC on :9090, so nothing is registered there yet).
func p(pattern string) string {
	i := strings.IndexByte(pattern, ' ')
	if i < 0 {
		return "/api" + pattern
	}
	return pattern[:i+1] + "/api" + pattern[i+1:]
}

func (a *API) Routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc(p("POST /auth/signup"), a.signup)
	mux.HandleFunc(p("POST /auth/login"), a.login)
	mux.HandleFunc(p("POST /auth/logout"), a.logout)
	mux.HandleFunc(p("GET /auth/me"), a.me)
	mux.HandleFunc(p("POST /auth/workspace"), a.switchWorkspace)
	mux.HandleFunc(p("GET /workspaces"), a.listWorkspaces)
	mux.HandleFunc(p("POST /workspaces"), a.createWorkspace)
	mux.HandleFunc(p("GET /workspaces/{id}/members"), a.listMembers)
	mux.HandleFunc(p("POST /workspaces/{id}/members"), a.addMember)
	mux.HandleFunc(p("DELETE /workspaces/{id}/members/{uid}"), a.removeMember)
	mux.HandleFunc(p("POST /sessions"), a.createSession)
	mux.HandleFunc(p("GET /sessions/{id}/events"), a.listEvents)
	mux.HandleFunc(p("POST /sessions/{id}/resume"), a.resumeSession)
	mux.HandleFunc(p("POST /sessions/{id}/feedback"), a.addFeedback)
	mux.HandleFunc(p("GET /evals"), a.getEvals)
	mux.HandleFunc(p("POST /evals/run"), a.runEvals)
	mux.HandleFunc(p("GET /evals/cases"), a.listEvalCases)
	mux.HandleFunc(p("POST /evals/cases"), a.createEvalCase)
	mux.HandleFunc(p("DELETE /evals/cases/{id}"), a.deleteEvalCase)
	mux.HandleFunc(p("GET /triggers"), a.listTriggers)
	mux.HandleFunc(p("POST /triggers"), a.createTrigger)
	mux.HandleFunc(p("DELETE /triggers/{id}"), a.deleteTrigger)
	mux.HandleFunc(p("POST /triggers/{id}/toggle"), a.toggleTrigger)
	mux.HandleFunc(p("GET /system/limits"), a.getSystemLimits)
	mux.HandleFunc(p("PUT /system/limits"), a.setSystemLimits)
	mux.HandleFunc(p("GET /reports/agents"), a.reportAgents)
	mux.HandleFunc(p("GET /reports/loops"), a.reportLoops)
	mux.HandleFunc(p("GET /reports/loops/{id}"), a.reportLoopDetail)
	mux.HandleFunc(p("GET /reports/timeseries"), a.reportTimeseries)
	mux.HandleFunc(p("POST /memory/search"), a.searchMemory)
	mux.HandleFunc(p("GET /search"), a.search)
	mux.HandleFunc(p("GET /agents"), a.listAgents)
	mux.HandleFunc(p("POST /agents"), a.createAgent)
	mux.HandleFunc(p("GET /agents/{id}"), a.getAgent)
	mux.HandleFunc(p("PUT /agents/{id}"), a.updateAgent)
	mux.HandleFunc(p("DELETE /agents/{id}"), a.deleteAgent)
	mux.HandleFunc(p("GET /groups"), a.listGroups)
	mux.HandleFunc(p("POST /groups"), a.createGroup)
	mux.HandleFunc(p("DELETE /groups/{id}"), a.deleteGroup)
	mux.HandleFunc(p("GET /kb"), a.listKBs)
	mux.HandleFunc(p("POST /kb"), a.createKB)
	mux.HandleFunc(p("DELETE /kb/{id}"), a.deleteKB)
	mux.HandleFunc(p("POST /kb/{id}/docs"), a.ingestDoc)
	mux.HandleFunc(p("GET /kb/{id}/files"), a.listFilesAPI)
	mux.HandleFunc(p("POST /kb/{id}/files"), a.upsertFile)
	mux.HandleFunc(p("POST /kb/{id}/upload"), a.uploadFiles)
	mux.HandleFunc(p("GET /kb/{id}/file"), a.getFileAPI)
	mux.HandleFunc(p("DELETE /kb/{id}/file"), a.deleteFileAPI)
	mux.HandleFunc(p("GET /kb/{id}/graph"), a.kbGraph)
	mux.HandleFunc(p("POST /kb/search"), a.searchKB)
	// Connectors = the integration layer: remote MCP-protocol servers (http/sse/stdio) + declarative
	// app connectors. One set of handlers.
	mux.HandleFunc(p("GET /connectors"), a.listConnectors)
	mux.HandleFunc(p("POST /connectors"), a.createConnector)
	mux.HandleFunc(p("GET /connectors/catalog"), a.connectorCatalogHandler)
	mux.HandleFunc(p("POST /connectors/{id}/test"), a.testConnector)
	mux.HandleFunc(p("GET /secrets"), a.listSecrets)
	mux.HandleFunc(p("POST /secrets"), a.createSecret)
	mux.HandleFunc(p("GET /secrets/access"), a.secretAccessLog)
	mux.HandleFunc(p("DELETE /secrets/{id}"), a.deleteSecret)
	mux.HandleFunc(p("GET /providers"), a.listProviders)
	mux.HandleFunc(p("POST /providers/{name}"), a.saveProvider)
	mux.HandleFunc(p("POST /providers/{name}/test"), a.testProvider)
	mux.HandleFunc(p("DELETE /providers/{name}"), a.deleteProvider)
	mux.HandleFunc(p("GET /models"), a.listModels)
	mux.HandleFunc(p("GET /skills"), a.listSkills)
	mux.HandleFunc(p("GET /skills/catalog"), a.skillCatalogHandler)
	mux.HandleFunc(p("POST /skills"), a.createSkill)
	mux.HandleFunc(p("POST /skills/import"), a.importSkill)
	mux.HandleFunc(p("POST /skills/upload"), a.uploadSkill)
	mux.HandleFunc(p("DELETE /skills/{id}"), a.deleteSkill)
	mux.HandleFunc(p("POST /loops"), a.createWork)
	mux.HandleFunc(p("GET /loops/{id}"), a.getWork)
	mux.HandleFunc(p("GET /loops/{id}/graph"), a.workGraph)
	mux.HandleFunc(p("POST /loops/{id}/tasks"), a.createTask)
	mux.HandleFunc(p("POST /loops/{id}/plan"), a.planWork)
	mux.HandleFunc(p("POST /loops/{id}/start"), a.startWork)
	mux.HandleFunc(p("POST /loops/{id}/tasks/{taskId}/rollback"), a.rollbackTask)
	mux.HandleFunc(p("POST /loops/{id}/fork"), a.forkWork)
	mux.HandleFunc(p("GET /governance"), a.getGovernance)
	mux.HandleFunc(p("PUT /governance"), a.setGovernance)
	mux.HandleFunc(p("GET /workspace/budget"), a.getWorkspaceBudget)
	mux.HandleFunc(p("POST /workspace/budget"), a.setWorkspaceBudget)
	mux.HandleFunc(p("POST /permission_rules"), a.createRule)
	mux.HandleFunc(p("DELETE /permission_rules/{id}"), a.deleteRule)
	mux.HandleFunc(p("POST /report"), a.report) // cockpit Overseer -> product
	mux.HandleFunc(p("GET /dashboard"), a.dashboard)
	mux.HandleFunc(p("GET /approvals"), a.listApprovals)

	// Public + unprefixed: external webhooks, OAuth (incl. provider callback), health probe.
	mux.HandleFunc("POST /hooks/{secret}", a.webhook)
	mux.HandleFunc("GET /oauth/providers", a.oauthProviders)
	mux.HandleFunc("GET /oauth/connections", a.oauthConnections)
	mux.HandleFunc("GET /oauth/{provider}/connect", a.oauthConnect)
	mux.HandleFunc("GET /oauth/{provider}/callback", a.oauthCallback)
	mux.HandleFunc("DELETE /oauth/{provider}", a.oauthDisconnect)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	return mux
}

func (a *API) createSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		WorkID    string   `json:"work_id"`
		Task      string   `json:"task"`
		AgentID   string   `json:"agent_id"`
		Chat      bool     `json:"chat"`
		Model     string   `json:"model"`     // chat attach: model for the ephemeral chat agent
		Skills    []string `json:"skills"`    // chat attach: skill ids to bind
		Knowledge []string `json:"knowledge"` // chat attach: kb ids to bind
		Rubric    string   `json:"rubric"`         // outcome mode: iterate until this rubric is met
		MaxIter   int      `json:"max_iterations"` // outcome mode cap (default 3)
		// images / PDFs sent with the first message: [{name, mime, data(base64)}]
		Attachments json.RawMessage `json:"attachments"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Task == "" {
		http.Error(w, "task required", http.StatusBadRequest)
		return
	}
	// Guardrail: block obvious junk before touching the store or launching a pod.
	if blocked, reason := promptJunk(body.Task); blocked {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "guardrail_blocked", "reason": reason})
		return
	}
	// Files on the first message travel like a follow-up message's files: as an inject_message
	// command (never through the Job spec / env). Validate them before anything is created.
	firstFiles := ""
	if len(body.Attachments) > 0 && string(body.Attachments) != "null" && string(body.Attachments) != "[]" {
		if a.commands == nil {
			http.Error(w, "attachments are not available on this server", http.StatusBadRequest)
			return
		}
		p, _ := json.Marshal(map[string]any{"message": "", "attachments": body.Attachments})
		if _, err := ws.CheckAttachments(string(p)); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		firstFiles = string(p)
	}
	// Agent-optional chat: no explicit agent but skills/knowledge/model attached -> create a
	// hidden per-chat agent carrying them, so the worker's GetAgent path applies them unchanged.
	// (Files count too: an agentless session runs the keyless demo plan, which reads no files.)
	if body.AgentID == "" && (len(body.Skills) > 0 || len(body.Knowledge) > 0 || body.Model != "" || firstFiles != "") {
		if err := a.validateAgent(r.Context(), agentBody{Model: body.Model, Skills: body.Skills, Knowledge: body.Knowledge}); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		chatID, err := a.store.CreateChatAgent(r.Context(), auth.Scope(r.Context()), body.Model)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := a.store.SetAgentSkills(r.Context(), chatID, body.Skills); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := a.store.SetAgentKnowledge(r.Context(), chatID, body.Knowledge); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		body.AgentID = chatID
	}
	if !a.agentExists(r.Context(), body.AgentID) {
		http.Error(w, "unknown agent_id", http.StatusBadRequest)
		return
	}
	if body.WorkID == "" {
		body.WorkID = "w-" + body.Task
	}
	// Governance: block over-budget, force approval when policy says gate_all.
	settings, _ := a.store.GetSettings(r.Context(), auth.OrgID(r.Context()))
	if settings.BudgetUSD > 0 && a.orgSpend(r.Context()) >= settings.BudgetUSD {
		http.Error(w, "org budget exceeded", http.StatusPaymentRequired)
		return
	}
	// Resolve the workspace this session runs in, and fail closed. A named agent must exist,
	// and a caller cannot launch another workspace's agent (cross-workspace IDOR) — closing
	// that also makes budget attribution unambiguous (target == caller's workspace).
	callerWS := auth.Scope(r.Context())
	targetWS := store.DefaultWorkspaceID
	if body.AgentID != "" {
		ag, err := a.store.GetAgent(r.Context(), body.AgentID)
		if err != nil || ag == nil {
			http.Error(w, "agent not found", http.StatusNotFound)
			return
		}
		if callerWS != "" && ag.WorkspaceID != "" && ag.WorkspaceID != callerWS {
			http.Error(w, "forbidden: agent belongs to another workspace", http.StatusForbidden)
			return
		}
		if ag.WorkspaceID != "" {
			targetWS = ag.WorkspaceID
		}
	}
	// Workspace budget: the session spends against targetWS (== caller's, cross-workspace now
	// blocked; default for agentless). Gate it alongside the org budget above.
	if wb, _ := a.store.GetWorkspaceBudget(r.Context(), targetWS); wb > 0 {
		if spend, _ := a.store.WorkspaceSpendUSD(r.Context(), targetWS); spend >= wb {
			http.Error(w, "workspace budget exceeded", http.StatusPaymentRequired)
			return
		}
	}
	id, err := a.launchSession(r.Context(), body.WorkID, body.Task, body.AgentID, body.Chat, settings, body.Rubric, body.MaxIter, firstFiles != "")
	if err != nil {
		writeLaunchErr(w, err)
		return
	}
	if firstFiles != "" { // the worker waits for this before its first turn (await_attachments)
		a.commands.SendWhenReady(id, &pb.Command{Type: "inject_message", Payload: firstFiles})
	}
	writeJSON(w, http.StatusCreated, map[string]string{"session_id": id, "work_id": body.WorkID})
}

// launchSession creates a session + launches a worker for it (warm pool, else a fresh Job),
// wiring the trace context + per-pod token. Shared by createSession and eval runs.
func (a *API) launchSession(ctx context.Context, workID, task, agentID string, chat bool, settings store.Settings, outcome ...any) (string, error) {
	rubric, maxIter, awaitFiles := "", 0, false
	if len(outcome) >= 2 { // optional (rubric string, maxIter int) for outcome-mode sessions
		rubric, _ = outcome[0].(string)
		maxIter, _ = outcome[1].(int)
	}
	if len(outcome) == 3 { // optional: the first message has files, delivered after launch
		awaitFiles, _ = outcome[2].(bool)
	}
	model := ""
	if agentID != "" {
		ag, err := a.store.GetAgent(ctx, agentID)
		if err != nil || ag == nil {
			// fail closed: can't confirm the agent's model, so we can't resolve its BYOK
			// key — don't silently launch on the platform default with a platform key.
			return "", fmt.Errorf("resolve agent %s for model credential: %w", agentID, err)
		}
		model = ag.Model
	}
	cred, err := a.resolveModelCred(ctx, model, auth.OrgID(ctx))
	if err != nil {
		return "", err // fail closed: BYOK model with no workspace key
	}
	if err := a.admitWorker(ctx, store.DefaultOrgID); err != nil {
		return "", err
	}
	id, err := a.store.CreateSession(ctx, workID, task, agentID)
	if err != nil {
		return "", err
	}
	return id, a.startWorker(ctx, id, workID, task, agentID, chat, settings, rubric, maxIter, cred, awaitFiles)
}

// startWorker hands an already-created session to a worker (warm pool, else a fresh Job),
// wiring the trace context + per-pod token. Shared by launchSession and Delegate.
func (a *API) startWorker(ctx context.Context, id, workID, task, agentID string, chat bool, settings store.Settings, rubric string, maxIter int, cred provider.ModelCredential, awaitFiles bool) error {
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	traceparent := carrier["traceparent"]
	if tid := oteltrace.SpanContextFromContext(ctx).TraceID(); tid.IsValid() {
		_ = a.store.SetSessionTrace(ctx, id, tid.String())
	}
	token, _ := a.store.IssueWorkerToken(ctx, workID, id, id)
	asg := &pb.Assignment{SessionId: id, Task: task, AgentId: agentID,
		Chat: chat, Gate: settings.GateAll, LoopPrompt: settings.EffectiveLoopPrompt(), Token: token, Traceparent: traceparent,
		Rubric: rubric, MaxIter: int32(maxIter), AwaitAttachments: awaitFiles,
		ModelCred: &pb.ModelCredential{Model: cred.Model, ApiKey: cred.APIKey, ApiBase: cred.APIBase}}
	switch {
	case a.pool != nil && a.pool.Assign(asg):
	case a.launcher != nil:
		spec := k8s.LaunchSpec{
			SessionID: id, WorkID: workID, Task: task, AgentID: agentID,
			Chat: chat, Gate: settings.GateAll, LoopPrompt: settings.EffectiveLoopPrompt(), Token: token, Traceparent: traceparent,
			Rubric: rubric, MaxIter: maxIter, AwaitAttachments: awaitFiles, SecretEnv: map[string]string{}}
		credJSON, _ := json.Marshal(cred)
		spec.SecretEnv["MODEL_CRED"] = string(credJSON)
		if _, err := a.launcher.LaunchWorker(ctx, spec); err != nil {
			return fmt.Errorf("launch worker: %w", err)
		}
	}
	return nil
}

func (a *API) listEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if ws, err := a.store.SessionWorkspace(r.Context(), id); err != nil || ws != auth.Scope(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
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
	hits, err := a.store.SearchMemory(r.Context(), auth.OrgID(r.Context()), vec, body.K)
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
