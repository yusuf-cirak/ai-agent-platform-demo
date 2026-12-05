package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

// IssueWorkerToken mints a per-pod token for a session. The token embeds
// {loop_id}-{pod_id} (so we can read them back) plus random entropy, and is stored
// for validation. loopID is the work/loop id; podID identifies the worker pod.
func (s *Store) IssueWorkerToken(ctx context.Context, loopID, podID, sessionID string) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := fmt.Sprintf("%s-%s-%s", loopID, podID, hex.EncodeToString(b))
	// expires_at is a backstop so a token dies even if RevokeWorkerToken never runs.
	_, err := s.pool.Exec(ctx,
		`INSERT INTO worker_tokens (token, loop_id, pod_id, session_id, expires_at)
		 VALUES ($1,$2,$3,$4, now() + interval '24 hours')`,
		token, loopID, podID, sessionID)
	return token, err
}

// ValidWorkerToken reports whether the token exists, isn't revoked, and isn't expired.
func (s *Store) ValidWorkerToken(ctx context.Context, token string) bool {
	var ok bool
	err := s.pool.QueryRow(ctx,
		`SELECT true FROM worker_tokens
		   WHERE token=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())`, token).Scan(&ok)
	return err == nil && ok
}

// WorkerTokenSession returns the session a (live) token is bound to, for per-request
// authorization (a token may only act on its own session).
func (s *Store) WorkerTokenSession(ctx context.Context, token string) (string, bool) {
	var sid string
	err := s.pool.QueryRow(ctx,
		`SELECT session_id FROM worker_tokens
		   WHERE token=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())`, token).Scan(&sid)
	return sid, err == nil
}

// liveTokenSession selects the session id of live token $1. worker_tokens.session_id is text
// and sessions.id is uuid: joining them directly fails ("operator does not exist: uuid = text"),
// which made every token->session lookup below fail on a real database.
const liveTokenSession = `SELECT wt.session_id::uuid FROM worker_tokens wt
	WHERE wt.token=$1 AND wt.revoked_at IS NULL AND (wt.expires_at IS NULL OR wt.expires_at > now())`

// AgentForWorkerToken resolves a live worker token to its bound session's agent + org, so
// RPCs can derive the caller's identity server-side instead of trusting client-supplied ids.
func (s *Store) AgentForWorkerToken(ctx context.Context, token string) (agentID, orgID string, err error) {
	err = s.pool.QueryRow(ctx,
		`SELECT coalesce(se.agent_id::text,''), se.org_id::text FROM sessions se
		  WHERE se.id = (`+liveTokenSession+`)`,
		token).Scan(&agentID, &orgID)
	return
}

// WorkspaceForWorkerToken resolves a live worker token to its session's workspace, so secret/
// skill resolution scopes to the session's workspace (fail-closed; never a client-supplied id).
func (s *Store) WorkspaceForWorkerToken(ctx context.Context, token string) (string, bool) {
	var ws string
	err := s.pool.QueryRow(ctx,
		`SELECT coalesce(se.workspace_id::text,'') FROM sessions se
		  WHERE se.id = (`+liveTokenSession+`)`,
		token).Scan(&ws)
	if err != nil || ws == "" {
		return "", false
	}
	return ws, true
}

// RevokeWorkerToken soft-deletes the session's token(s) when its work is done.
func (s *Store) RevokeWorkerToken(ctx context.Context, sessionID string) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE worker_tokens SET revoked_at=now() WHERE session_id=$1 AND revoked_at IS NULL`, sessionID)
	return err
}
