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

// RevokeWorkerToken soft-deletes the session's token(s) when its work is done.
func (s *Store) RevokeWorkerToken(ctx context.Context, sessionID string) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE worker_tokens SET revoked_at=now() WHERE session_id=$1 AND revoked_at IS NULL`, sessionID)
	return err
}
