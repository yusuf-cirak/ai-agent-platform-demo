package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

// ErrDelegateRefused: the parent is not running, is already at the depth limit, or has
// used up its child quota.
var ErrDelegateRefused = errors.New("delegation refused: depth or child limit reached, or parent not running")

// CreateChildSession inserts a subagent session under parentID. Tenant (org + workspace),
// agent and work are COPIED FROM THE PARENT ROW in one statement — never taken from the
// caller — so a child can't land in another tenant or run a different (more capable) agent.
// The depth and fan-out limits are enforced in the same statement.
func (s *Store) CreateChildSession(ctx context.Context, parentID, task string, maxDepth, maxChildren int) (string, error) {
	id := uuid.NewString()
	ct, err := s.pool.Exec(ctx,
		`INSERT INTO sessions (id, work_id, task, status, org_id, agent_id, workspace_id, parent_session_id, depth)
		 SELECT $1, p.work_id, $3, 'pending', p.org_id, p.agent_id, p.workspace_id, p.id, p.depth + 1
		   FROM sessions p
		  WHERE p.id = $2 AND p.status = 'running' AND p.depth < $4
		    AND (SELECT count(*) FROM sessions c WHERE c.parent_session_id = p.id) < $5`,
		id, parentID, task, maxDepth, maxChildren)
	if err != nil {
		return "", err
	}
	if ct.RowsAffected() == 0 {
		return "", ErrDelegateRefused
	}
	return id, nil
}

// SessionResult returns a finished session's final answer (TaskCompleted summary) or its
// failure reason (TaskFailed error); "" when it has neither yet.
func (s *Store) SessionResult(ctx context.Context, id string) (string, error) {
	var out string
	err := s.pool.QueryRow(ctx,
		`SELECT coalesce(payload->>'summary', payload->>'error', '')
		   FROM events WHERE session_id = $1 AND type IN ('TaskCompleted','TaskFailed')
		  ORDER BY seq DESC LIMIT 1`, id).Scan(&out)
	if err != nil {
		return "", nil // no terminal event (e.g. suspended)
	}
	return out, nil
}
