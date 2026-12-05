package inttest

import (
	"context"
	"errors"
	"testing"

	"aapcp/internal/store"
)

// Child sessions inherit the parent's tenant and are bounded in depth and fan-out.
func TestCreateChildSessionLimits(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()

	parent, err := st.CreateSession(ctx, "w-delegate-test", "parent", "")
	if err != nil {
		t.Fatal(err)
	}
	// a parent that is not running may not delegate
	if _, err := st.CreateChildSession(ctx, parent, "c", "", 2, 8); !errors.Is(err, store.ErrDelegateRefused) {
		t.Fatalf("pending parent: want refusal, got %v", err)
	}
	_ = st.SetStatus(ctx, parent, "running")

	child, err := st.CreateChildSession(ctx, parent, "child task", "", 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	pOrg, _ := st.SessionOrg(ctx, parent)
	cOrg, _ := st.SessionOrg(ctx, child)
	pWS, _ := st.SessionWorkspace(ctx, parent)
	cWS, _ := st.SessionWorkspace(ctx, child)
	if cOrg != pOrg || cWS != pWS {
		t.Fatalf("child tenant (%s,%s) != parent (%s,%s)", cOrg, cWS, pOrg, pWS)
	}
	// fan-out limit (1) reached
	if _, err := st.CreateChildSession(ctx, parent, "c2", "", 2, 1); !errors.Is(err, store.ErrDelegateRefused) {
		t.Fatalf("fan-out: want refusal, got %v", err)
	}
	// depth: child (1) may spawn a grandchild (2) under max 2, the grandchild may not go deeper
	_ = st.SetStatus(ctx, child, "running")
	grand, err := st.CreateChildSession(ctx, child, "g", "", 2, 8)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SetStatus(ctx, grand, "running")
	if _, err := st.CreateChildSession(ctx, grand, "gg", "", 2, 8); !errors.Is(err, store.ErrDelegateRefused) {
		t.Fatalf("depth: want refusal, got %v", err)
	}
	for _, id := range []string{grand, child, parent} { // leave nothing "running" behind
		_ = st.SetStatus(ctx, id, "failed")
	}
}
