package store

import (
	"context"

	"github.com/google/uuid"
)

type EvalCase struct {
	ID        string `json:"id"`
	AgentID   string `json:"agent_id"`
	AgentName string `json:"agent_name"`
	Task      string `json:"task"`
	Rubric    string `json:"rubric"`
}

type EvalRun struct {
	ID        string `json:"id"`
	CaseID    string `json:"case_id"`
	SessionID string `json:"session_id"`
	Task      string `json:"task"`
	Status    string `json:"status"`  // session status
	Score     *int   `json:"score"`   // nil until judged
	Verdict   string `json:"verdict"`
}

func (s *Store) CreateEvalCase(ctx context.Context, orgID, agentID, task, rubric string) (string, error) {
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx,
		`INSERT INTO eval_cases (id, org_id, workspace_id, agent_id, task, rubric) VALUES ($1,(SELECT org_id FROM workspaces WHERE id=$2),$2,$3,$4,$5)`,
		id, orgID, nullUUID(agentID), task, rubric)
	return id, err
}

func (s *Store) ListEvalCases(ctx context.Context, orgID string) ([]EvalCase, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT c.id, coalesce(c.agent_id::text,''), coalesce(a.name,''), c.task, c.rubric
		   FROM eval_cases c LEFT JOIN agents a ON a.id = c.agent_id
		  WHERE c.workspace_id=$1 ORDER BY c.created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EvalCase{}
	for rows.Next() {
		var c EvalCase
		if err := rows.Scan(&c.ID, &c.AgentID, &c.AgentName, &c.Task, &c.Rubric); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteEvalCase removes an eval case (+ its runs) by id, scoped to the caller's workspace.
// Returns (false, nil) if the id doesn't exist or belongs to another workspace.
func (s *Store) DeleteEvalCase(ctx context.Context, id, workspaceID string) (bool, error) {
	var owned bool
	if err := s.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM eval_cases WHERE id=$1 AND workspace_id=$2)`, id, workspaceID,
	).Scan(&owned); err != nil {
		return false, err
	}
	if !owned {
		return false, nil
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM eval_runs WHERE case_id=$1`, id); err != nil {
		return false, err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM eval_cases WHERE id=$1`, id)
	return true, err
}

func (s *Store) CreateEvalRun(ctx context.Context, caseID, sessionID string) (string, error) {
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx,
		`INSERT INTO eval_runs (id, case_id, session_id) VALUES ($1,$2,$3)`, id, caseID, sessionID)
	return id, err
}

func (s *Store) ListEvalRuns(ctx context.Context, orgID string) ([]EvalRun, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT r.id, r.case_id, r.session_id, c.task, s.status, r.score, r.verdict
		   FROM eval_runs r
		   JOIN eval_cases c ON c.id = r.case_id
		   JOIN sessions s ON s.id = r.session_id
		  WHERE c.workspace_id=$1 ORDER BY r.created_at DESC LIMIT 100`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EvalRun{}
	for rows.Next() {
		var r EvalRun
		if err := rows.Scan(&r.ID, &r.CaseID, &r.SessionID, &r.Task, &r.Status, &r.Score, &r.Verdict); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PendingEval is a completed-but-unscored run ready for the LLM judge.
type PendingEval struct {
	RunID, Task, Rubric, Answer string
}

func (s *Store) UnscoredCompleted(ctx context.Context, orgID string) ([]PendingEval, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT r.id, c.task, c.rubric,
		        coalesce((SELECT e.payload->>'summary' FROM events e
		                   WHERE e.session_id=r.session_id AND e.type='TaskCompleted'
		                   ORDER BY e.seq DESC LIMIT 1), '')
		   FROM eval_runs r
		   JOIN eval_cases c ON c.id = r.case_id
		   JOIN sessions s ON s.id = r.session_id
		  WHERE c.workspace_id=$1 AND r.score IS NULL AND s.status='completed'`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PendingEval{}
	for rows.Next() {
		var p PendingEval
		if err := rows.Scan(&p.RunID, &p.Task, &p.Rubric, &p.Answer); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) ScoreEvalRun(ctx context.Context, runID string, score int, verdict string) error {
	_, err := s.pool.Exec(ctx, `UPDATE eval_runs SET score=$2, verdict=$3 WHERE id=$1`, runID, score, verdict)
	return err
}
