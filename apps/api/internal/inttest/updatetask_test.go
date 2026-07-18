package inttest

import (
	"context"
	"testing"

	"aapcp/internal/pb"
	"aapcp/internal/runtimesvc"
	"aapcp/internal/store"
)

// An agent records the outcome of its work_task via UpdateTask (resolved from the session).
func TestUpdateTask(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()

	workID, err := st.CreateLoop(ctx, store.DefaultWorkspaceID, "w")
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := st.CreateTask(ctx, workID, "", "do it", nil)
	if err != nil {
		t.Fatal(err)
	}
	sid, err := st.CreateTaskSession(ctx, store.DefaultOrgID, workID, taskID, "", "do it")
	if err != nil {
		t.Fatal(err)
	}

	srv := runtimesvc.NewServer(st, runtimesvc.NewCommandRouter(), nil, nil, nil)
	resp, err := srv.UpdateTask(ctx, &pb.UpdateTaskRequest{SessionId: sid, Status: "completed", Result: "shipped it"})
	if err != nil || !resp.Ok {
		t.Fatalf("UpdateTask ok=%v err=%v", resp.GetOk(), err)
	}

	work, err := st.GetLoop(ctx, workID)
	if err != nil {
		t.Fatal(err)
	}
	var found *store.Task
	for i := range work.Tasks {
		if work.Tasks[i].ID == taskID {
			found = &work.Tasks[i]
		}
	}
	if found == nil || found.Status != "completed" {
		t.Fatalf("task not completed: %+v", found)
	}

	// a session not tied to a task -> ok:false
	plain, _ := st.CreateSession(ctx, "w", "x", "")
	r2, _ := srv.UpdateTask(ctx, &pb.UpdateTaskRequest{SessionId: plain, Status: "completed"})
	if r2.Ok {
		t.Fatal("expected ok=false for a task-less session")
	}
}
