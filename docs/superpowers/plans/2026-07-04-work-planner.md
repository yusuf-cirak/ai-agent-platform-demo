# Work Planner Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a CP-side LLM planner that decomposes a Work (Loop) goal into a task DAG, assigns each task to an org agent, and either proposes it for review or auto-runs it.

**Architecture:** New `internal/planner` package makes one LiteLLM `/chat/completions` call (mirroring `runtimesvc.GradeOutcome`) behind a `ChatFn` seam, parses+validates the returned JSON DAG (task cap, cycle, dangling-dep, agent-name resolution), and returns `[]PlannedTask`. A new `POST /loops/{id}/plan` API handler wires goal + workspace agents → planner → `store.ReplacePendingTasks` (atomic tx: delete pending, insert new), then optionally `scheduler.StartLoop`. Fail-closed-soft: any failure sets the Loop `planning_failed` and returns 422. No proto/worker changes.

**Tech Stack:** Go 1.22 (net/http ServeMux, pgx), existing LiteLLM proxy, vanilla JS UI. Reference spec: `docs/superpowers/specs/2026-07-04-work-planner-design.md`.

---

## File structure

- **Create `control-plane/internal/planner/planner.go`** — types (`AgentInfo`, `PlannedTask`, `ChatFn`), `Plan()` (parse + validate + resolve), `stripJSONFence` (duplicated tiny helper), `NewLiteLLMChat()` (the real HTTP seam).
- **Create `control-plane/internal/planner/planner_test.go`** — pure unit tests with an injected `ChatFn`.
- **Modify `control-plane/internal/store/works.go`** — add `NewTask` type + `ReplacePendingTasks(ctx, workID, []NewTask)` (tx).
- **Create `control-plane/internal/inttest/planner_test.go`** — DB integration test for `ReplacePendingTasks`.
- **Modify `control-plane/internal/api/works.go`** — add `planWork` handler.
- **Modify `control-plane/internal/api/api.go`** — add `planChat` field + `WithPlanChat` builder + register `POST /loops/{id}/plan`.
- **Create `control-plane/internal/api/works_plan_test.go`** — handler test (fail-closed + happy path via injected `planChat`).
- **Modify `control-plane/web/loops.html`** — "Auto-plan" button + goal input + `auto_run` checkbox + proposed-DAG render + `planning_failed` message.

No schema change: the `loops.status` column is free-text `TEXT` (no CHECK enum), so `planning_failed` needs no migration.

---

## Task 1: `planner` package — types + `Plan()` validation/parse

**Files:**
- Create: `control-plane/internal/planner/planner.go`
- Test: `control-plane/internal/planner/planner_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// control-plane/internal/planner/planner_test.go
package planner

import (
	"context"
	"testing"
)

func fakeChat(out string) ChatFn {
	return func(ctx context.Context, prompt string) (string, error) { return out, nil }
}

var agents = []AgentInfo{{ID: "a1", Name: "Researcher", Soul: "digs"}, {ID: "a2", Name: "Writer", Soul: "writes"}}

func TestPlanHappyFenced(t *testing.T) {
	out := "```json\n{\"tasks\":[" +
		"{\"key\":\"t1\",\"title\":\"research\",\"agent\":\"Researcher\",\"depends_on\":[]}," +
		"{\"key\":\"t2\",\"title\":\"write\",\"agent\":\"Writer\",\"depends_on\":[\"t1\"]}]}\n```"
	tasks, err := Plan(context.Background(), "goal", agents, fakeChat(out))
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(tasks) != 2 {
		t.Fatalf("want 2 tasks, got %d", len(tasks))
	}
	if tasks[0].Key != "t1" || tasks[0].AgentID != "a1" {
		t.Errorf("t1 resolve wrong: %+v", tasks[0])
	}
	if len(tasks[1].DependsOn) != 1 || tasks[1].DependsOn[0] != "t1" {
		t.Errorf("t2 depends_on wrong: %+v", tasks[1].DependsOn)
	}
}

func TestPlanUnknownAgentFallsBackToFirst(t *testing.T) {
	out := `{"tasks":[{"key":"t1","title":"x","agent":"Ghost","depends_on":[]}]}`
	tasks, err := Plan(context.Background(), "g", agents, fakeChat(out))
	if err != nil {
		t.Fatal(err)
	}
	if tasks[0].AgentID != "a1" { // first scoped agent
		t.Errorf("want fallback a1, got %s", tasks[0].AgentID)
	}
}

func TestPlanEmptyTasksErrors(t *testing.T) {
	if _, err := Plan(context.Background(), "g", agents, fakeChat(`{"tasks":[]}`)); err == nil {
		t.Fatal("want error on empty tasks")
	}
}

func TestPlanCapExceeded(t *testing.T) {
	out := `{"tasks":[`
	for i := 0; i < 21; i++ {
		if i > 0 {
			out += ","
		}
		out += `{"key":"k` + string(rune('a'+i)) + `","title":"t","agent":"Researcher","depends_on":[]}`
	}
	out += `]}`
	if _, err := Plan(context.Background(), "g", agents, fakeChat(out)); err == nil {
		t.Fatal("want error over cap")
	}
}

func TestPlanCycleRejected(t *testing.T) {
	out := `{"tasks":[{"key":"t1","title":"a","agent":"Researcher","depends_on":["t2"]},` +
		`{"key":"t2","title":"b","agent":"Writer","depends_on":["t1"]}]}`
	if _, err := Plan(context.Background(), "g", agents, fakeChat(out)); err == nil {
		t.Fatal("want cycle error")
	}
}

func TestPlanDanglingDepRejected(t *testing.T) {
	out := `{"tasks":[{"key":"t1","title":"a","agent":"Researcher","depends_on":["ghost"]}]}`
	if _, err := Plan(context.Background(), "g", agents, fakeChat(out)); err == nil {
		t.Fatal("want dangling-dep error")
	}
}

func TestPlanNoAgentsErrors(t *testing.T) {
	out := `{"tasks":[{"key":"t1","title":"a","agent":"X","depends_on":[]}]}`
	if _, err := Plan(context.Background(), "g", nil, fakeChat(out)); err == nil {
		t.Fatal("want error when org has no agents")
	}
}

func TestPlanBadJSONErrors(t *testing.T) {
	if _, err := Plan(context.Background(), "g", agents, fakeChat("not json at all")); err == nil {
		t.Fatal("want parse error")
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd control-plane && go test ./internal/planner/ 2>&1 | head`
Expected: FAIL — build error, `Plan`/`ChatFn`/`AgentInfo`/`PlannedTask` undefined.

- [ ] **Step 3: Write the implementation**

```go
// control-plane/internal/planner/planner.go

// Package planner turns a Work goal into a task DAG via a single LiteLLM call.
// It mirrors runtimesvc.GradeOutcome (CP-side LLM, structured JSON) — no worker pod.
package planner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const maxTasks = 20

// AgentInfo is one assignable agent, scoped to the caller's workspace.
type AgentInfo struct {
	ID   string
	Name string
	Soul string
}

// PlannedTask is a validated task. DependsOn holds task Keys (not IDs); the caller
// maps keys->IDs at insert time. AgentID is already resolved (or the fallback agent).
type PlannedTask struct {
	Key       string
	Title     string
	AgentID   string
	DependsOn []string
}

// ChatFn is the LLM seam: given a prompt, return the raw model text. Tests inject a fake.
type ChatFn func(ctx context.Context, prompt string) (string, error)

const systemPrompt = "You are a project planner for an autonomous multi-agent org. Break the GOAL " +
	"into an ordered DAG of concrete tasks. Assign each task to the best-fit agent by name from the " +
	"AGENTS list. Reply ONLY as JSON, no prose:\n" +
	`{"tasks":[{"key":"t1","title":"<imperative task>","agent":"<agent name>","depends_on":["<key>",...]}]}` +
	"\nRules: keys are unique short ids; depends_on references only other keys in this list; keep it a DAG " +
	"(no cycles); at most 20 tasks; a task with no prerequisites has depends_on: []."

// Plan calls the LLM, parses and validates the DAG, and resolves agent names to IDs.
// Fail-closed: any malformed/empty/over-cap/cyclic/dangling plan returns an error.
func Plan(ctx context.Context, goal string, agents []AgentInfo, chat ChatFn) ([]PlannedTask, error) {
	if len(agents) == 0 {
		return nil, fmt.Errorf("no agents in workspace to assign tasks to")
	}
	byName := make(map[string]string, len(agents))
	for _, a := range agents {
		byName[strings.ToLower(strings.TrimSpace(a.Name))] = a.ID
	}
	fallbackID := agents[0].ID

	var ab strings.Builder
	for _, a := range agents {
		fmt.Fprintf(&ab, "- %s: %s\n", a.Name, a.Soul)
	}
	prompt := "AGENTS:\n" + ab.String() + "\nGOAL:\n" + goal

	raw, err := chat(ctx, prompt)
	if err != nil {
		return nil, fmt.Errorf("planner llm call: %w", err)
	}
	c := stripJSONFence(raw)
	if !strings.HasPrefix(c, "{") {
		return nil, fmt.Errorf("planner: non-JSON output")
	}
	var parsed struct {
		Tasks []struct {
			Key       string   `json:"key"`
			Title     string   `json:"title"`
			Agent     string   `json:"agent"`
			DependsOn []string `json:"depends_on"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(c), &parsed); err != nil {
		return nil, fmt.Errorf("planner: bad JSON: %w", err)
	}
	if len(parsed.Tasks) == 0 {
		return nil, fmt.Errorf("planner: no tasks produced")
	}
	if len(parsed.Tasks) > maxTasks {
		return nil, fmt.Errorf("planner: %d tasks exceeds cap %d", len(parsed.Tasks), maxTasks)
	}

	keys := make(map[string]bool, len(parsed.Tasks))
	for _, t := range parsed.Tasks {
		if strings.TrimSpace(t.Key) == "" || strings.TrimSpace(t.Title) == "" {
			return nil, fmt.Errorf("planner: task missing key or title")
		}
		if keys[t.Key] {
			return nil, fmt.Errorf("planner: duplicate key %q", t.Key)
		}
		keys[t.Key] = true
	}

	out := make([]PlannedTask, 0, len(parsed.Tasks))
	for _, t := range parsed.Tasks {
		for _, dep := range t.DependsOn {
			if !keys[dep] {
				return nil, fmt.Errorf("planner: task %q depends on unknown key %q", t.Key, dep)
			}
		}
		agentID, ok := byName[strings.ToLower(strings.TrimSpace(t.Agent))]
		if !ok {
			agentID = fallbackID
		}
		out = append(out, PlannedTask{Key: t.Key, Title: t.Title, AgentID: agentID, DependsOn: t.DependsOn})
	}
	if err := checkAcyclic(out); err != nil {
		return nil, err
	}
	return out, nil
}

// checkAcyclic runs Kahn's algorithm; a non-empty remainder means a cycle.
func checkAcyclic(tasks []PlannedTask) error {
	indeg := make(map[string]int, len(tasks))
	for _, t := range tasks {
		if _, ok := indeg[t.Key]; !ok {
			indeg[t.Key] = 0
		}
	}
	edges := make(map[string][]string) // dep -> dependents
	for _, t := range tasks {
		for _, dep := range t.DependsOn {
			edges[dep] = append(edges[dep], t.Key)
			indeg[t.Key]++
		}
	}
	queue := []string{}
	for k, d := range indeg {
		if d == 0 {
			queue = append(queue, k)
		}
	}
	seen := 0
	for len(queue) > 0 {
		k := queue[0]
		queue = queue[1:]
		seen++
		for _, dep := range edges[k] {
			indeg[dep]--
			if indeg[dep] == 0 {
				queue = append(queue, dep)
			}
		}
	}
	if seen != len(tasks) {
		return fmt.Errorf("planner: task graph has a cycle")
	}
	return nil
}

// stripJSONFence removes a leading ```json / ``` fence (duplicated from runtimesvc; tiny).
func stripJSONFence(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(s, "```json")
		s = strings.TrimPrefix(s, "```")
		if i := strings.LastIndex(s, "```"); i >= 0 {
			s = s[:i]
		}
	}
	return strings.TrimSpace(s)
}

// NewLiteLLMChat returns a ChatFn that POSTs to a LiteLLM proxy (mirrors GradeOutcome).
func NewLiteLLMChat(url, model, apiKey string) ChatFn {
	return func(ctx context.Context, prompt string) (string, error) {
		body, _ := json.Marshal(map[string]any{
			"model": model,
			"messages": []map[string]string{
				{"role": "system", "content": systemPrompt},
				{"role": "user", "content": prompt},
			},
		})
		req, _ := http.NewRequestWithContext(ctx, "POST", url+"/chat/completions", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+apiKey)
		resp, err := (&http.Client{Timeout: 45 * time.Second}).Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		var out struct {
			Choices []struct {
				Message struct{ Content string } `json:"message"`
			} `json:"choices"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || len(out.Choices) == 0 {
			return "", fmt.Errorf("planner: empty LLM response")
		}
		return out.Choices[0].Message.Content, nil
	}
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd control-plane && go test ./internal/planner/ -v 2>&1 | tail -20`
Expected: PASS — all 8 tests ok.

- [ ] **Step 5: Commit**

```bash
git add control-plane/internal/planner/
git commit -m "feat(planner): DAG plan parse+validate (cap/cycle/dangling/agent-resolve)"
```

---

## Task 2: store — `NewTask` + `ReplacePendingTasks` (atomic re-plan)

**Files:**
- Modify: `control-plane/internal/store/works.go`
- Test: `control-plane/internal/inttest/planner_test.go`

- [ ] **Step 1: Write the failing integration test**

Mirror the DB-pool harness that `scheduler_test.go` uses (`store.New(ctx, dsn())` +
`t.Skipf` when no Postgres; `dsn()` lives in `flow_test.go`; agentless tasks via `""`):

```go
// control-plane/internal/inttest/planner_test.go
package inttest

import (
	"context"
	"testing"

	"aapcp/internal/store"
)

func TestReplacePendingTasks(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()

	workID, err := st.CreateLoop(ctx, store.DefaultWorkspaceID, "goal")
	if err != nil {
		t.Fatal(err)
	}

	// seed 3 agentless tasks in distinct states (agentless "" == scheduler_test pattern)
	tRun, _ := st.CreateTask(ctx, workID, "", "running-one", nil)
	tDone, _ := st.CreateTask(ctx, workID, "", "done-one", nil)
	_, _ = st.CreateTask(ctx, workID, "", "pending-one", nil)
	_ = st.SetTaskStatus(ctx, tRun, "running")
	_ = st.SetTaskStatus(ctx, tDone, "completed")

	// re-plan: two new agentless tasks with an internal dependency
	err = st.ReplacePendingTasks(ctx, workID, []store.NewTask{
		{Key: "n1", AgentID: "", Title: "new-a", DependsOn: nil},
		{Key: "n2", AgentID: "", Title: "new-b", DependsOn: []string{"n1"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	loop, err := st.GetLoop(ctx, workID)
	if err != nil {
		t.Fatal(err)
	}
	titles := map[string]store.Task{}
	for _, tk := range loop.Tasks {
		titles[tk.Title] = tk
	}
	if _, ok := titles["pending-one"]; ok {
		t.Error("old pending task should be deleted")
	}
	if _, ok := titles["running-one"]; !ok {
		t.Error("running task must be preserved")
	}
	if _, ok := titles["done-one"]; !ok {
		t.Error("completed task must be preserved")
	}
	nb, ok := titles["new-b"]
	if !ok {
		t.Fatal("new-b not inserted")
	}
	na := titles["new-a"]
	if len(nb.DependsOn) != 1 || nb.DependsOn[0] != na.ID {
		t.Errorf("new-b depends_on should map key n1 -> new-a ID %s, got %v", na.ID, nb.DependsOn)
	}
	if nb.Status != "pending" {
		t.Errorf("new task should be pending, got %s", nb.Status)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd control-plane && go test ./internal/inttest/ -run TestReplacePendingTasks 2>&1 | head`
Expected: FAIL — `store.NewTask` / `ReplacePendingTasks` undefined. (If no DB is configured, the harness skips — in that case verify via `go build ./...` that the new store code compiles, then run the DB test in CI/local Postgres.)

- [ ] **Step 3: Implement in `works.go`**

Add near the `Task` type:

```go
// NewTask is one planned task for ReplacePendingTasks. Key is a plan-local id used to
// wire DependsOn (also keys) before real IDs exist; the store maps keys->generated IDs.
type NewTask struct {
	Key       string
	AgentID   string
	Title     string
	DependsOn []string // holds Keys of other NewTasks
}
```

Add the method (uses `github.com/google/uuid`, already imported in this file):

```go
// ReplacePendingTasks atomically deletes this work's pending tasks and inserts the given
// plan (all pending). running/completed/failed tasks are preserved. DependsOn keys are
// resolved to freshly-generated IDs within the new plan only.
func (s *Store) ReplacePendingTasks(ctx context.Context, workID string, tasks []NewTask) error {
	ids := make(map[string]string, len(tasks)) // key -> generated id
	for _, t := range tasks {
		ids[t.Key] = uuid.NewString()
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `DELETE FROM loop_tasks WHERE work_id=$1 AND status='pending'`, workID); err != nil {
		return err
	}
	for _, t := range tasks {
		deps := make([]string, 0, len(t.DependsOn))
		for _, k := range t.DependsOn {
			deps = append(deps, ids[k]) // every key validated by planner; guaranteed present
		}
		var agent any // empty agent_id -> NULL (uuid column), same as CreateTask
		if t.AgentID != "" {
			agent = t.AgentID
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO loop_tasks (id, work_id, agent_id, title, status, depends_on)
			 VALUES ($1,$2,$3,$4,'pending',$5::uuid[])`,
			ids[t.Key], workID, agent, t.Title, deps); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
```

> Table is `loop_tasks` (confirmed against `CreateTask` + `listTasks`): columns
> `id, work_id, agent_id, title, depends_on` (+ `status`, DEFAULT `'pending'`). `CreateTask`
> omits status (relies on the default); here we set `'pending'` explicitly, which is equivalent.

- [ ] **Step 4: Run to verify it passes**

Run: `cd control-plane && go build ./... && go test ./internal/inttest/ -run TestReplacePendingTasks 2>&1 | tail`
Expected: PASS (or SKIP if no DB — then at minimum `go build` is clean).

- [ ] **Step 5: Commit**

```bash
git add control-plane/internal/store/works.go control-plane/internal/inttest/planner_test.go
git commit -m "feat(store): ReplacePendingTasks — atomic re-plan preserving running/done"
```

---

## Task 3: api — `POST /loops/{id}/plan` handler + wiring

**Files:**
- Modify: `control-plane/internal/api/api.go` (field + builder + route)
- Modify: `control-plane/internal/api/works.go` (handler)
- Test: `control-plane/internal/api/works_plan_test.go`

- [ ] **Step 1: Write the failing handler tests**

```go
// control-plane/internal/api/works_plan_test.go
package api

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"aapcp/internal/planner"
)

// planWork should 422 when no ChatFn/LiteLLM is available (fail-closed-soft).
func TestPlanWorkFailClosedNoChat(t *testing.T) {
	a := &API{} // planChat nil, no LITELLM_URL
	req := httptest.NewRequest("POST", "/loops/w1/plan", strings.NewReader(`{"goal":"x"}`))
	req.SetPathValue("id", "w1")
	rec := httptest.NewRecorder()
	a.planWork(rec, req)
	if rec.Code != 422 {
		t.Fatalf("want 422 fail-closed, got %d", rec.Code)
	}
}

// buildPlannedTasks maps planner output -> store.NewTask (pure helper, no DB).
func TestBuildPlannedTasks(t *testing.T) {
	in := []planner.PlannedTask{
		{Key: "t1", Title: "a", AgentID: "a1", DependsOn: nil},
		{Key: "t2", Title: "b", AgentID: "a2", DependsOn: []string{"t1"}},
	}
	out := buildPlannedTasks(in)
	if len(out) != 2 || out[1].Key != "t2" || out[1].DependsOn[0] != "t1" || out[1].AgentID != "a2" {
		t.Fatalf("mapping wrong: %+v", out)
	}
}

var _ = context.Background
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd control-plane && go test ./internal/api/ -run 'TestPlanWork|TestBuildPlanned' 2>&1 | head`
Expected: FAIL — `planWork` / `buildPlannedTasks` / `planChat` undefined.

- [ ] **Step 3a: Add the `planChat` field + builder + route in `api.go`**

In the `API` struct (near `scheduler`), add:

```go
	planChat planner.ChatFn // planner LLM seam; nil -> built from LITELLM_URL per request
```

Add the import `"aapcp/internal/planner"` to `api.go`.

Add a builder next to the other `With*` methods:

```go
// WithPlanChat overrides the planner LLM seam (tests inject a fake).
func (a *API) WithPlanChat(fn planner.ChatFn) *API { a.planChat = fn; return a }
```

In `Routes()`, next to the other `/loops/{id}/...` lines (after line 232):

```go
	mux.HandleFunc("POST /loops/{id}/plan", a.planWork)
```

- [ ] **Step 3b: Add the handler + helper in `works.go`**

Add the import `"aapcp/internal/planner"` and `"os"` to `works.go` if not present.

```go
// planWork decomposes a Work goal into a task DAG via the CP-side planner, then either
// returns the proposed DAG (default) or auto-runs it (auto_run). Fail-closed-soft: any
// planner failure sets the Work planning_failed and returns 422.
func (a *API) planWork(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	workID := r.PathValue("id")
	var b struct {
		Goal    string `json:"goal"`
		AutoRun bool   `json:"auto_run"`
	}
	_ = json.NewDecoder(r.Body).Decode(&b)

	loop, err := a.store.GetLoop(ctx, workID)
	if err != nil {
		http.Error(w, "work not found", http.StatusNotFound)
		return
	}
	if loop.OrgID != auth.OrgID(ctx) { // no cross-org planning
		http.Error(w, "work not found", http.StatusNotFound)
		return
	}
	goal := strings.TrimSpace(b.Goal)
	if goal == "" {
		goal = loop.Goal
	}
	if goal == "" {
		http.Error(w, "goal required", http.StatusBadRequest)
		return
	}

	agentRows, err := a.store.ListAgents(ctx, auth.Scope(ctx)) // workspace-scoped
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	agents := make([]planner.AgentInfo, 0, len(agentRows))
	for _, ag := range agentRows {
		agents = append(agents, planner.AgentInfo{ID: ag.ID, Name: ag.Name, Soul: ag.Soul})
	}

	chat := a.planChat
	if chat == nil {
		url := os.Getenv("LITELLM_URL")
		if url == "" {
			_ = a.store.SetLoopStatus(ctx, workID, "planning_failed")
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{
				"error": "planner unavailable", "detail": "LITELLM_URL not configured"})
			return
		}
		model := os.Getenv("PLANNER_MODEL")
		if model == "" {
			model = "auto"
		}
		key := os.Getenv("LITELLM_API_KEY")
		if key == "" {
			key = "sk-noauth"
		}
		chat = planner.NewLiteLLMChat(url, model, key)
	}

	tasks, err := planner.Plan(ctx, goal, agents, chat)
	if err != nil {
		_ = a.store.SetLoopStatus(ctx, workID, "planning_failed")
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{
			"error": "planning failed", "detail": err.Error()})
		return
	}
	if err := a.store.ReplacePendingTasks(ctx, workID, buildPlannedTasks(tasks)); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if b.AutoRun {
		if a.scheduler == nil {
			http.Error(w, "scheduler unavailable", http.StatusServiceUnavailable)
			return
		}
		if err := a.admitLoop(ctx, loop.OrgID); err != nil {
			writeLaunchErr(w, err)
			return
		}
		if err := a.scheduler.StartLoop(ctx, workID); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	fresh, _ := a.store.GetLoop(ctx, workID)
	writeJSON(w, http.StatusOK, map[string]any{"auto_run": b.AutoRun, "work": fresh})
}

// buildPlannedTasks maps planner output to the store's NewTask shape (fields are identical).
func buildPlannedTasks(in []planner.PlannedTask) []store.NewTask {
	out := make([]store.NewTask, 0, len(in))
	for _, t := range in {
		out = append(out, store.NewTask{Key: t.Key, AgentID: t.AgentID, Title: t.Title, DependsOn: t.DependsOn})
	}
	return out
}
```

> Verify the imports block of `works.go` includes `aapcp/internal/store`, `aapcp/internal/auth`, `os`, `strings` — add whichever are missing. Confirm `writeLaunchErr` + `admitLoop` signatures match (grep them if the build complains).

- [ ] **Step 4: Run to verify tests pass + full build**

Run: `cd control-plane && go build ./... && go test ./internal/api/ -run 'TestPlanWork|TestBuildPlanned' -v 2>&1 | tail`
Expected: PASS — both tests ok.

- [ ] **Step 5: Commit**

```bash
git add control-plane/internal/api/
git commit -m "feat(api): POST /loops/{id}/plan — planner handler (propose + auto_run, fail-closed)"
```

---

## Task 4: web — Auto-plan UI in `loops.html`

**Files:**
- Modify: `control-plane/web/loops.html`

- [ ] **Step 1: Read the current work/task UI to match style**

Run: `grep -nE "createTask|/tasks|/start|fetch\(|renderTask|goal" control-plane/web/loops.html | head`
Reuse the existing task-render + fetch helpers; do not introduce a new style.

- [ ] **Step 2: Add the Auto-plan control**

Near the manual "add task" / start controls for a Work, add (match the file's existing element/attribute style — this is illustrative markup, adapt IDs to the file):

```html
<div class="autoplan">
  <input id="planGoal" placeholder="Goal (blank = use Work goal)" />
  <label><input type="checkbox" id="planAutoRun" /> run immediately</label>
  <button id="planBtn">✨ Auto-plan</button>
  <span id="planMsg"></span>
</div>
<script>
async function autoPlan(workId) {
  const goal = document.getElementById('planGoal').value.trim();
  const auto_run = document.getElementById('planAutoRun').checked;
  const msg = document.getElementById('planMsg');
  msg.textContent = 'planning…';
  const res = await fetch(`/loops/${workId}/plan`, {
    method: 'POST', headers: {'Content-Type': 'application/json'},
    body: JSON.stringify({ goal, auto_run })
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) { // 422 planning_failed / 4xx
    msg.textContent = '✗ ' + (data.detail || data.error || 'planning failed') + ' — retry or add tasks manually';
    return;
  }
  msg.textContent = auto_run ? '✓ planned & started' : '✓ planned — review the DAG, then Start';
  location.reload(); // re-render the task DAG (reuse existing render on load)
}
document.getElementById('planBtn').addEventListener('click', () => autoPlan(CURRENT_WORK_ID));
</script>
```

> Wire `CURRENT_WORK_ID` to however this page already tracks the open Work's id (grep for the variable the start/fork buttons use, and reuse it — do not invent a new one).

- [ ] **Step 3: Manual smoke check (build embeds the HTML)**

Run: `cd control-plane && go build ./...`
Expected: clean build (HTML is `//go:embed`-ed; a syntax-broken template won't fail build but will render wrong — eyeball the diff).

- [ ] **Step 4: Commit**

```bash
git add control-plane/web/loops.html
git commit -m "feat(web): Auto-plan button on Works — propose/auto_run + failure message"
```

---

## Task 5: Full verification

- [ ] **Step 1: Whole build + all Go tests**

Run: `cd control-plane && go build ./... && go test ./... 2>&1 | tail -25`
Expected: planner tests PASS; inttest PASS or SKIP (DB-gated); no build breaks.

- [ ] **Step 2: Live end-to-end (needs a working provider key)**

With the stack up (control plane + LiteLLM with a non-exhausted key), and an org that has ≥2 agents:
1. Create a Work with a goal (e.g. "Write a blog post about our Q3 launch").
2. POST `/loops/{id}/plan` with `{"auto_run": false}` → 200, returns a task DAG; tasks assigned across the agents; `depends_on` wired.
3. Verify in the UI the DAG renders; click Start → scheduler runs the tasks in order.
4. POST plan again with tasks running/done present → pending refreshed, running/done preserved.
5. Point `LITELLM_URL` at nothing (or unset) → POST plan → 422 `planning_failed`, no empty run.

> Note: provider keys in the current dev env are quota-exhausted (Gemini free-tier 20/day). The deterministic planner tests (Task 1/2/3) prove the logic; step 2 needs a live key to demo.

- [ ] **Step 3: Commit any fixes, then update the roadmap plan**

Mark the B-epic "planner splits a Work into tasks" item done in
`C:\Users\yusuf\.claude\plans\ai-agent-ai-chat-modular-rabbit.md` if it tracks it.

---

## Notes / deviations from spec

- **No `WorkPlanned` event.** The events table is session-scoped; planning is a Work-level
  act with no session. The persisted task rows + loop status ARE the durable record. (Add a
  work-level event stream later if audit needs it — out of scope here.)
- **Agent fallback = first workspace agent** (not empty), because the scheduler needs a
  valid `agent_id`; an org with zero agents → `planning_failed`.
- **Loop scope is org-level** (the `loops` table carries `org_id`, not `workspace_id`);
  agents are workspace-scoped. Handler enforces `loop.OrgID == auth.OrgID(ctx)`.
