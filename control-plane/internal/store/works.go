package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// ErrNotRollbackable means the task isn't in a state that can be rolled back (only
// completed/failed tasks are — a pending task has no result to undo).
var ErrNotRollbackable = errors.New("task not rollbackable")

type Loop struct {
	ID     string `json:"id"`
	OrgID  string `json:"org_id"`
	Goal   string `json:"goal"`
	Status string `json:"status"`
	Tasks  []Task `json:"tasks"`
}

type Task struct {
	ID        string   `json:"id"`
	WorkID    string   `json:"work_id"`
	AgentID   string   `json:"agent_id"`
	AgentName string   `json:"agent_name"`
	Title     string   `json:"title"`
	DependsOn []string `json:"depends_on"`
	Status    string   `json:"status"`
}

// NewTask is one planned task for ReplacePendingTasks. Key is a plan-local id used to
// wire DependsOn (also keys) before real IDs exist; the store maps keys->generated IDs.
type NewTask struct {
	Key       string
	AgentID   string
	Title     string
	DependsOn []string // holds Keys of other NewTasks
}

func (s *Store) CreateLoop(ctx context.Context, orgID, goal string) (string, error) {
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx, `INSERT INTO loops (id, org_id, workspace_id, goal) VALUES ($1,(SELECT org_id FROM workspaces WHERE id=$2),$2,$3)`, id, orgID, goal)
	return id, err
}

func (s *Store) SetLoopStatus(ctx context.Context, workID, status string) error {
	_, err := s.pool.Exec(ctx, `UPDATE loops SET status=$2 WHERE id=$1`, workID, status)
	return err
}

func (s *Store) CreateTask(ctx context.Context, workID, agentID, title string, dependsOn []string) (string, error) {
	id := uuid.NewString()
	var agent any
	if agentID != "" {
		agent = agentID
	}
	if dependsOn == nil {
		dependsOn = []string{}
	}
	_, err := s.pool.Exec(ctx,
		`INSERT INTO loop_tasks (id, work_id, agent_id, title, depends_on) VALUES ($1,$2,$3,$4,$5::uuid[])`,
		id, workID, agent, title, dependsOn)
	return id, err
}

func (s *Store) SetTaskStatus(ctx context.Context, taskID, status string) error {
	_, err := s.pool.Exec(ctx, `UPDATE loop_tasks SET status=$2 WHERE id=$1`, taskID, status)
	return err
}

// SetTaskStatusIfRunning transitions a task to a terminal status ONLY if it is currently
// running. Returns false (no update) otherwise. Used by OnSessionTerminal so a task that a
// rollback just reset to pending can't be flipped back to completed/failed by the reaped or
// naturally-terminating session's late event.
func (s *Store) SetTaskStatusIfRunning(ctx context.Context, taskID, status string) (bool, error) {
	ct, err := s.pool.Exec(ctx, `UPDATE loop_tasks SET status=$2 WHERE id=$1 AND status='running'`, taskID, status)
	return ct.RowsAffected() > 0, err
}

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

	// Serialize concurrent planners on the same Work: without this row lock, two
	// overlapping re-plans (e.g. a double-clicked plan button) each DELETE only the
	// pending rows visible in their pre-commit snapshot, so their new task sets UNION
	// instead of last-writer-wins — blowing past the task cap. FOR UPDATE forces the
	// second tx to wait and re-snapshot, so its DELETE sees the first tx's inserts.
	if _, err := tx.Exec(ctx, `SELECT id FROM loops WHERE id=$1 FOR UPDATE`, workID); err != nil {
		return err
	}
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

// SetTaskResult records the agent's outcome on its task (status + result text).
func (s *Store) SetTaskResult(ctx context.Context, taskID, status, result string) error {
	_, err := s.pool.Exec(ctx, `UPDATE loop_tasks SET status=$2, result=$3 WHERE id=$1`, taskID, status, result)
	return err
}

// RollbackTask resets a completed/failed task and all its transitive downstream dependents
// to pending (clearing results), cancelling any running sessions among them. Returns the
// reset task ids and the ids of sessions it cancelled. Atomic; serialized on the loop row.
func (s *Store) RollbackTask(ctx context.Context, workID, taskID string) (resetIDs, cancelledSessions []string, err error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id::text, status, depends_on::text[] FROM loop_tasks WHERE work_id=$1`, workID)
	if err != nil {
		return nil, nil, err
	}
	type row struct {
		id, status string
		deps       []string
	}
	var all []row
	target := ""
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.status, &r.deps); err != nil {
			rows.Close()
			return nil, nil, err
		}
		all = append(all, r)
		if r.id == taskID {
			target = r.status
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if target == "" {
		return nil, nil, fmt.Errorf("task %s not in work %s", taskID, workID)
	}
	if target != "completed" && target != "failed" {
		return nil, nil, ErrNotRollbackable
	}

	inSet := map[string]bool{taskID: true}
	for changed := true; changed; {
		changed = false
		for _, r := range all {
			if inSet[r.id] {
				continue
			}
			for _, d := range r.deps {
				if inSet[d] {
					inSet[r.id] = true
					changed = true
					break
				}
			}
		}
	}
	resetIDs = make([]string, 0, len(inSet))
	for id := range inSet {
		resetIDs = append(resetIDs, id)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT id FROM loops WHERE id=$1 FOR UPDATE`, workID); err != nil {
		return nil, nil, err
	}
	crows, err := tx.Query(ctx,
		`SELECT id::text FROM sessions WHERE work_task_id = ANY($1::uuid[]) AND status='running'`, resetIDs)
	if err != nil {
		return nil, nil, err
	}
	for crows.Next() {
		var sid string
		if err := crows.Scan(&sid); err != nil {
			crows.Close()
			return nil, nil, err
		}
		cancelledSessions = append(cancelledSessions, sid)
	}
	crows.Close()
	if err := crows.Err(); err != nil {
		return nil, nil, err
	}
	if len(cancelledSessions) > 0 {
		if _, err := tx.Exec(ctx,
			`UPDATE sessions SET status='cancelled', ended_at=now() WHERE id = ANY($1::uuid[])`,
			cancelledSessions); err != nil {
			return nil, nil, err
		}
	}
	// result is NOT NULL DEFAULT '' (see schema_aaop.sql), so clear it to '' not NULL.
	if _, err := tx.Exec(ctx,
		`UPDATE loop_tasks SET status='pending', result='' WHERE id = ANY($1::uuid[])`, resetIDs); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, nil, err
	}
	return resetIDs, cancelledSessions, nil
}

// RunningLoopIDs returns ids of loops currently running (for the scheduler re-advance tick).
func (s *Store) RunningLoopIDs(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id::text FROM loops WHERE status='running'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// LoopTaskIDs returns the task ids belonging to a work (for validating depends_on).
func (s *Store) LoopTaskIDs(ctx context.Context, workID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id::text FROM loop_tasks WHERE work_id=$1`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) GetLoop(ctx context.Context, workID string) (*Loop, error) {
	w := &Loop{}
	if err := s.pool.QueryRow(ctx, `SELECT id, org_id, goal, status FROM loops WHERE id=$1`, workID).
		Scan(&w.ID, &w.OrgID, &w.Goal, &w.Status); err != nil {
		return nil, err
	}
	tasks, err := s.listTasks(ctx, `WHERE t.work_id=$1 ORDER BY t.created_at`, workID)
	if err != nil {
		return nil, err
	}
	w.Tasks = tasks
	return w, nil
}

// ReadyTasks: pending tasks whose dependencies are all completed (empty deps = ready).
func (s *Store) ReadyTasks(ctx context.Context, workID string) ([]Task, error) {
	return s.listTasks(ctx, `WHERE t.work_id=$1 AND t.status='pending'
		AND NOT EXISTS (
			SELECT 1 FROM unnest(t.depends_on) dep
			JOIN loop_tasks d ON d.id = dep WHERE d.status <> 'completed')
		ORDER BY t.created_at`, workID)
}

func (s *Store) listTasks(ctx context.Context, where string, args ...any) ([]Task, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.work_id, coalesce(t.agent_id::text,''), coalesce(a.name,''),
		       t.title, t.depends_on::text[], t.status
		  FROM loop_tasks t LEFT JOIN agents a ON a.id = t.agent_id `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		var t Task
		if err := rows.Scan(&t.ID, &t.WorkID, &t.AgentID, &t.AgentName, &t.Title, &t.DependsOn, &t.Status); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) LoopCounts(ctx context.Context, workID string) (pending, running, done, failed int, err error) {
	err = s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status='pending'), count(*) FILTER (WHERE status='running'),
		       count(*) FILTER (WHERE status='completed'), count(*) FILTER (WHERE status='failed')
		  FROM loop_tasks WHERE work_id=$1`, workID).Scan(&pending, &running, &done, &failed)
	return
}

// GraphNode is one task in the execution graph, enriched with its session + metrics.
type GraphNode struct {
	TaskID    string   `json:"task_id"`
	Title     string   `json:"title"`
	AgentName string   `json:"agent_name"`
	Status    string   `json:"status"`
	DependsOn []string `json:"depends_on"`
	SessionID string   `json:"session_id"`
	Tokens    int      `json:"tokens"`
	ToolCalls int      `json:"tool_calls"`
}

type LoopGraph struct {
	Goal   string      `json:"goal"`
	Status string      `json:"status"`
	Nodes  []GraphNode `json:"nodes"`
}

// LoopGraph is a read-model over loop_tasks + sessions + events — nodes (tasks
// with status/agent/session/metrics) and edges (depends_on). No new tables.
func (s *Store) LoopGraph(ctx context.Context, workID string) (*LoopGraph, error) {
	g := &LoopGraph{}
	if err := s.pool.QueryRow(ctx, `SELECT goal, status FROM loops WHERE id=$1`, workID).
		Scan(&g.Goal, &g.Status); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.title, coalesce(a.name,''), t.status, t.depends_on::text[],
		       coalesce(s.id::text,''),
		       coalesce(sum((e.payload->'usage'->>'prompt_tokens')::int)
		              + sum((e.payload->'usage'->>'completion_tokens')::int), 0),
		       count(*) FILTER (WHERE e.type='ToolExecuted')
		  FROM loop_tasks t
		  LEFT JOIN agents a ON a.id = t.agent_id
		  LEFT JOIN sessions s ON s.work_task_id = t.id
		  LEFT JOIN events e ON e.session_id = s.id
		 WHERE t.work_id = $1
		 GROUP BY t.id, a.name, s.id
		 ORDER BY t.created_at`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	g.Nodes = []GraphNode{}
	for rows.Next() {
		var n GraphNode
		if err := rows.Scan(&n.TaskID, &n.Title, &n.AgentName, &n.Status, &n.DependsOn,
			&n.SessionID, &n.Tokens, &n.ToolCalls); err != nil {
			return nil, err
		}
		g.Nodes = append(g.Nodes, n)
	}
	return g, rows.Err()
}

// ForkLoop duplicates a work + its task DAG (new ids, remapped deps) so it can be
// re-run with edits. The fork starts fresh (all tasks pending).
func (s *Store) ForkLoop(ctx context.Context, workID string) (string, error) {
	src, err := s.GetLoop(ctx, workID)
	if err != nil {
		return "", err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)

	newWork := uuid.NewString()
	// copy org_id + workspace_id straight from the source loop (a fork stays in its workspace)
	if _, err := tx.Exec(ctx, `INSERT INTO loops (id, org_id, workspace_id, goal) SELECT $1, org_id, workspace_id, $3 FROM loops WHERE id=$2`,
		newWork, workID, src.Goal+" (fork)"); err != nil {
		return "", err
	}
	idMap := map[string]string{}
	for _, t := range src.Tasks {
		idMap[t.ID] = uuid.NewString()
	}
	for _, t := range src.Tasks {
		deps := make([]string, 0, len(t.DependsOn))
		for _, d := range t.DependsOn {
			if nd, ok := idMap[d]; ok {
				deps = append(deps, nd)
			}
		}
		var agent any
		if t.AgentID != "" {
			agent = t.AgentID
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO loop_tasks (id, work_id, agent_id, title, depends_on) VALUES ($1,$2,$3,$4,$5::uuid[])`,
			idMap[t.ID], newWork, agent, t.Title, deps); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return newWork, nil
}

// CreateTaskSession inserts a session linked to a work_task (so the runtime can
// advance the DAG when it finishes).
func (s *Store) CreateTaskSession(ctx context.Context, orgID, workID, taskID, agentID, task string) (string, error) {
	id := uuid.NewString()
	var agent any
	if agentID != "" {
		agent = agentID
	}
	// a task-session inherits its agent's tenant + workspace (agentless -> the passed scope).
	_, err := s.pool.Exec(ctx,
		`INSERT INTO sessions (id, work_id, task, status, org_id, agent_id, work_task_id, workspace_id)
		 VALUES ($1,$2,$3,'pending',
		         COALESCE((SELECT org_id FROM agents WHERE id=$5), $4),
		         $5, $6,
		         COALESCE((SELECT workspace_id FROM agents WHERE id=$5), $7))`,
		id, workID, task, orgID, agent, taskID, DefaultWorkspaceID)
	return id, err
}

// TaskForSession returns the work_task + work this session belongs to (if any).
func (s *Store) TaskForSession(ctx context.Context, sessionID string) (taskID, workID string, err error) {
	var t, w *string
	err = s.pool.QueryRow(ctx, `SELECT work_task_id::text, work_id FROM sessions WHERE id=$1`, sessionID).Scan(&t, &w)
	if t != nil {
		taskID = *t
	}
	if w != nil {
		workID = *w
	}
	return
}

// UpstreamSummaries returns the final answers of a task's completed dependencies,
// so they can be handed to the downstream agent as context.
func (s *Store) UpstreamSummaries(ctx context.Context, dependsOn []string) ([]string, error) {
	if len(dependsOn) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT coalesce(e.payload->>'summary','')
		  FROM sessions s JOIN events e ON e.session_id = s.id AND e.type='TaskCompleted'
		 WHERE s.work_task_id = ANY($1::uuid[])`, dependsOn)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var sum string
		if err := rows.Scan(&sum); err != nil {
			return nil, err
		}
		if sum != "" {
			out = append(out, sum)
		}
	}
	return out, rows.Err()
}
