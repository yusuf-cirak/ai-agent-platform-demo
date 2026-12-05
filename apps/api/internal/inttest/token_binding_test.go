package inttest

import (
	"context"
	"testing"

	"aapcp/internal/store"
)

// A live worker token resolves to its session's agent, org and workspace (worker_tokens.session_id
// is text, sessions.id is uuid) — the per-token authorization of the worker RPCs depends on it.
func TestWorkerTokenResolvesSession(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()

	agent, err := st.CreateAgent(ctx, store.DefaultWorkspaceID, store.AgentInput{Name: "token-binding-test"})
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteAgent(ctx, agent)
	sid, err := st.CreateSession(ctx, "w-token-binding", "t", agent)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := st.IssueWorkerToken(ctx, "w-token-binding", sid, sid)
	if err != nil {
		t.Fatal(err)
	}

	gotAgent, gotOrg, err := st.AgentForWorkerToken(ctx, tok)
	if err != nil || gotAgent != agent || gotOrg != store.DefaultOrgID {
		t.Fatalf("AgentForWorkerToken = (%q, %q, %v), want (%q, %q)", gotAgent, gotOrg, err, agent, store.DefaultOrgID)
	}
	if ws, ok := st.WorkspaceForWorkerToken(ctx, tok); !ok || ws != store.DefaultWorkspaceID {
		t.Fatalf("WorkspaceForWorkerToken = (%q, %v), want %q", ws, ok, store.DefaultWorkspaceID)
	}

	// revoked or unknown tokens resolve to nothing
	if err := st.RevokeWorkerToken(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AgentForWorkerToken(ctx, tok); err == nil {
		t.Fatal("revoked token must not resolve to an agent")
	}
	if _, ok := st.WorkspaceForWorkerToken(ctx, "garbage"); ok {
		t.Fatal("unknown token must not resolve to a workspace")
	}
}
