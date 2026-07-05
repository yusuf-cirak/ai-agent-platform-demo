package inttest

import (
	"context"
	"testing"

	"aapcp/internal/store"
)

func TestWorkspaceBudgetRoundTrip(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()

	ws := store.DefaultWorkspaceID
	if err := st.SetWorkspaceBudget(ctx, ws, 12.50); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetWorkspaceBudget(ctx, ws)
	if err != nil || got != 12.50 {
		t.Fatalf("want 12.50, got %v err=%v", got, err)
	}
	if err := st.SetWorkspaceBudget(ctx, ws, 0); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetWorkspaceBudget(ctx, ws); got != 0 {
		t.Fatalf("want 0 after upsert, got %v", got)
	}
	if _, err := st.WorkspaceSpendUSD(ctx, ws); err != nil {
		t.Fatalf("WorkspaceSpendUSD: %v", err)
	}
}
