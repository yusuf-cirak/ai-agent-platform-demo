package inttest

import (
	"context"
	"strings"
	"testing"

	"aapcp/internal/store"
)

// A per-pod token: issued (embeds loop-pod), valid until revoked on session end.
func TestWorkerToken(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()

	tok, err := st.IssueWorkerToken(ctx, "loop1", "pod1", "sess1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tok, "loop1-pod1-") {
		t.Fatalf("token should embed loop-pod, got %q", tok)
	}
	if !st.ValidWorkerToken(ctx, tok) {
		t.Fatal("freshly issued token should be valid")
	}
	if st.ValidWorkerToken(ctx, "garbage") {
		t.Fatal("unknown token should be invalid")
	}
	if err := st.RevokeWorkerToken(ctx, "sess1"); err != nil {
		t.Fatal(err)
	}
	if st.ValidWorkerToken(ctx, tok) {
		t.Fatal("revoked token should be invalid")
	}
}
