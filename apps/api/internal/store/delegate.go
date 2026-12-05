package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrDelegateRefused: the parent is not running, is already at the depth limit, or has
// used up its child quota.
var ErrDelegateRefused = errors.New("delegation refused: depth or child limit reached, or parent not running")

// CreateChildSession inserts a subagent session under parentID. Tenant (org + workspace),
// agent and work are COPIED FROM THE PARENT ROW in one statement — never taken from the
// caller — so a child can't land in another tenant or run a different (more capable) agent.
// The depth and fan-out limits are enforced in the same statement. key ("" = none) is the
// parent's idempotency key for this delegate call: a second insert with the same parent + key
// creates nothing (unique index) and is reported as a refusal — see ChildByDelegateKey.
func (s *Store) CreateChildSession(ctx context.Context, parentID, task, key string, maxDepth, maxChildren int) (string, error) {
	id := uuid.NewString()
	ct, err := s.pool.Exec(ctx,
		`INSERT INTO sessions (id, work_id, task, status, org_id, agent_id, workspace_id, parent_session_id, depth, delegate_key)
		 SELECT $1, p.work_id, $3, 'pending', p.org_id, p.agent_id, p.workspace_id, p.id, p.depth + 1, $6
		   FROM sessions p
		  WHERE p.id = $2 AND p.status = 'running' AND p.depth < $4
		    AND (SELECT count(*) FROM sessions c WHERE c.parent_session_id = p.id) < $5
		 ON CONFLICT DO NOTHING`,
		id, parentID, task, maxDepth, maxChildren, key)
	if err != nil {
		return "", err
	}
	if ct.RowsAffected() == 0 {
		return "", ErrDelegateRefused
	}
	return id, nil
}

// ChildByDelegateKey returns the child a parent already started for an idempotency key.
func (s *Store) ChildByDelegateKey(ctx context.Context, parentID, key string) (string, bool) {
	if key == "" {
		return "", false
	}
	var id string
	err := s.pool.QueryRow(ctx,
		`SELECT id FROM sessions WHERE parent_session_id = $1 AND delegate_key = $2`, parentID, key).Scan(&id)
	return id, err == nil
}

// WorkspaceSessionState resolves a worker Job / workspace-claim name back to its session: the
// name carries the first 12 hex digits of the session id. Returns the session's status and its
// last activity (latest event, else end / creation). found=false: no such session; two
// matches are an error (never guess which session a claim belongs to).
func (s *Store) WorkspaceSessionState(ctx context.Context, idPrefix string) (found bool, status string, lastActive time.Time, err error) {
	rows, err := s.pool.Query(ctx,
		`SELECT s.status, GREATEST(s.created_at, COALESCE(s.ended_at, s.created_at),
		                 COALESCE((SELECT to_timestamp(max(e.ts)) FROM events e WHERE e.session_id = s.id), s.created_at))
		   FROM sessions s WHERE replace(s.id::text, '-', '') LIKE $1 || '%' LIMIT 2`, idPrefix)
	if err != nil {
		return false, "", time.Time{}, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		if n++; n > 1 {
			return false, "", time.Time{}, errors.New("session id prefix is ambiguous")
		}
		if err := rows.Scan(&status, &lastActive); err != nil {
			return false, "", time.Time{}, err
		}
	}
	return n == 1, status, lastActive, rows.Err()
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
