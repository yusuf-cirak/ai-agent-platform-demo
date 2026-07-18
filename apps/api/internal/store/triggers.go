package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type Trigger struct {
	ID           string `json:"id"`
	AgentID      string `json:"agent_id"`
	AgentName    string `json:"agent_name"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	Spec         string `json:"spec"`
	TaskTemplate string `json:"task_template"`
	Secret       string `json:"secret"`
	Enabled      bool   `json:"enabled"`
	LastRun      string `json:"last_run"`
	NextRun      string `json:"next_run"`
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func (s *Store) CreateTrigger(ctx context.Context, orgID, agentID, name, kind, spec, taskTemplate, secret string, nextRun time.Time) (string, error) {
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx,
		`INSERT INTO triggers (id, org_id, workspace_id, agent_id, name, kind, spec, task_template, secret, next_run)
		 VALUES ($1,(SELECT org_id FROM workspaces WHERE id=$2),$2,$3,$4,$5,$6,$7,$8,$9)`,
		id, orgID, nullUUID(agentID), name, kind, spec, taskTemplate, secret, nullTime(nextRun))
	return id, err
}

func (s *Store) ListTriggers(ctx context.Context, orgID string) ([]Trigger, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT t.id, coalesce(t.agent_id::text,''), coalesce(a.name,''), t.name, t.kind, t.spec,
		        t.task_template, t.secret, t.enabled,
		        coalesce(to_char(t.last_run,'YYYY-MM-DD HH24:MI'),''),
		        coalesce(to_char(t.next_run,'YYYY-MM-DD HH24:MI'),'')
		   FROM triggers t LEFT JOIN agents a ON a.id = t.agent_id
		  WHERE t.workspace_id=$1 ORDER BY t.created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Trigger{}
	for rows.Next() {
		var t Trigger
		if err := rows.Scan(&t.ID, &t.AgentID, &t.AgentName, &t.Name, &t.Kind, &t.Spec,
			&t.TaskTemplate, &t.Secret, &t.Enabled, &t.LastRun, &t.NextRun); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteTrigger removes a trigger by id, scoped to the caller's workspace. Returns
// (false, nil) if the id doesn't exist or belongs to another workspace.
func (s *Store) DeleteTrigger(ctx context.Context, id, workspaceID string) (bool, error) {
	ct, err := s.pool.Exec(ctx, `DELETE FROM triggers WHERE id=$1 AND workspace_id=$2`, id, workspaceID)
	return ct.RowsAffected() > 0, err
}

// SetTriggerEnabled toggles a trigger, scoped to the caller's workspace. Returns
// (false, nil) if the id doesn't exist or belongs to another workspace.
func (s *Store) SetTriggerEnabled(ctx context.Context, id, workspaceID string, enabled bool, nextRun time.Time) (bool, error) {
	ct, err := s.pool.Exec(ctx, `UPDATE triggers SET enabled=$2, next_run=$3 WHERE id=$1 AND workspace_id=$4`,
		id, enabled, nullTime(nextRun), workspaceID)
	return ct.RowsAffected() > 0, err
}

// DueCron is a cron trigger ready to fire.
type DueCron struct {
	ID, AgentID, TaskTemplate, Spec string
	Kind, Cursor                    string // Kind: "cron"|"connector"; Cursor: connector dedupe state
}

func (s *Store) DueCronTriggers(ctx context.Context, now time.Time) ([]DueCron, error) {
	// both cron (fire the task template) and connector (poll on schedule) triggers are due-by-spec
	rows, err := s.pool.Query(ctx,
		`SELECT id, coalesce(agent_id::text,''), task_template, spec, kind, coalesce(cursor,'')
		   FROM triggers WHERE kind IN ('cron','connector') AND enabled AND next_run IS NOT NULL AND next_run <= $1`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DueCron{}
	for rows.Next() {
		var d DueCron
		if err := rows.Scan(&d.ID, &d.AgentID, &d.TaskTemplate, &d.Spec, &d.Kind, &d.Cursor); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SetTriggerCursor persists a connector trigger's dedupe cursor after a poll.
func (s *Store) SetTriggerCursor(ctx context.Context, id, cursor string) error {
	_, err := s.pool.Exec(ctx, `UPDATE triggers SET cursor=$2 WHERE id=$1`, id, cursor)
	return err
}

func (s *Store) AdvanceTrigger(ctx context.Context, id string, lastRun, nextRun time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE triggers SET last_run=$2, next_run=$3 WHERE id=$1`,
		id, nullTime(lastRun), nullTime(nextRun))
	return err
}

// TriggerBySecret resolves an enabled webhook trigger by its path secret.
func (s *Store) TriggerBySecret(ctx context.Context, secret string) (agentID, taskTemplate string, ok bool) {
	err := s.pool.QueryRow(ctx,
		`SELECT coalesce(agent_id::text,''), task_template FROM triggers
		   WHERE kind='webhook' AND enabled AND secret=$1`, secret).Scan(&agentID, &taskTemplate)
	return agentID, taskTemplate, err == nil
}
