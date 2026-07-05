package inttest

import (
	"context"
	"errors"
	"testing"

	"aapcp/internal/store"
)

func TestRollbackTaskResetsTransitiveDownstream(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()

	workID, err := st.CreateLoop(ctx, store.DefaultWorkspaceID, "goal")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := st.CreateTask(ctx, workID, "", "A", nil)
	b, _ := st.CreateTask(ctx, workID, "", "B", []string{a})
	c, _ := st.CreateTask(ctx, workID, "", "C", []string{b})
	for _, id := range []string{a, b, c} {
		_ = st.SetTaskResult(ctx, id, "completed", "done")
	}

	reset, cancelled, err := st.RollbackTask(ctx, workID, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(cancelled) != 0 {
		t.Errorf("no running sessions expected, got %v", cancelled)
	}
	in := func(s []string, v string) bool {
		for _, x := range s {
			if x == v {
				return true
			}
		}
		return false
	}
	if !in(reset, b) || !in(reset, c) || in(reset, a) {
		t.Fatalf("reset set should be {B,C} not A: %v", reset)
	}
	loop, _ := st.GetLoop(ctx, workID)
	byTitle := map[string]store.Task{}
	for _, tk := range loop.Tasks {
		byTitle[tk.Title] = tk
	}
	if byTitle["A"].Status != "completed" {
		t.Error("A must stay completed")
	}
	if byTitle["B"].Status != "pending" || byTitle["C"].Status != "pending" {
		t.Errorf("B and C must be pending: B=%s C=%s", byTitle["B"].Status, byTitle["C"].Status)
	}
}

func TestRollbackTaskGuardsPending(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()
	workID, _ := st.CreateLoop(ctx, store.DefaultWorkspaceID, "g")
	p, _ := st.CreateTask(ctx, workID, "", "P", nil)
	if _, _, err := st.RollbackTask(ctx, workID, p); !errors.Is(err, store.ErrNotRollbackable) {
		t.Fatalf("want ErrNotRollbackable, got %v", err)
	}
}
