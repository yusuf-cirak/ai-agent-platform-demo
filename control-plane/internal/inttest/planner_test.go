package inttest

import (
	"context"
	"testing"

	"aapcp/internal/store"
)

func TestReplacePendingTasks(t *testing.T) {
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

	// seed 3 agentless tasks in distinct states
	tRun, _ := st.CreateTask(ctx, workID, "", "running-one", nil)
	tDone, _ := st.CreateTask(ctx, workID, "", "done-one", nil)
	_, _ = st.CreateTask(ctx, workID, "", "pending-one", nil)
	_ = st.SetTaskStatus(ctx, tRun, "running")
	_ = st.SetTaskStatus(ctx, tDone, "completed")

	// re-plan: two new agentless tasks with an internal dependency
	err = st.ReplacePendingTasks(ctx, workID, []store.NewTask{
		{Key: "n1", AgentID: "", Title: "new-a", DependsOn: nil},
		{Key: "n2", AgentID: "", Title: "new-b", DependsOn: []string{"n1"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	loop, err := st.GetLoop(ctx, workID)
	if err != nil {
		t.Fatal(err)
	}
	titles := map[string]store.Task{}
	for _, tk := range loop.Tasks {
		titles[tk.Title] = tk
	}
	if _, ok := titles["pending-one"]; ok {
		t.Error("old pending task should be deleted")
	}
	if _, ok := titles["running-one"]; !ok {
		t.Error("running task must be preserved")
	}
	if _, ok := titles["done-one"]; !ok {
		t.Error("completed task must be preserved")
	}
	nb, ok := titles["new-b"]
	if !ok {
		t.Fatal("new-b not inserted")
	}
	na := titles["new-a"]
	if len(nb.DependsOn) != 1 || nb.DependsOn[0] != na.ID {
		t.Errorf("new-b depends_on should map key n1 -> new-a ID %s, got %v", na.ID, nb.DependsOn)
	}
	if nb.Status != "pending" {
		t.Errorf("new task should be pending, got %s", nb.Status)
	}
}
