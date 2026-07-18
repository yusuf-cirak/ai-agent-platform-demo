package inttest

import (
	"context"
	"strings"
	"sync"
	"testing"

	"aapcp/internal/k8s"
	"aapcp/internal/pb"
	"aapcp/internal/scheduler"
	"aapcp/internal/store"
)

type launchRec struct{ sessionID, task, agentID string }

type fakeLauncher struct {
	mu       sync.Mutex
	launched []launchRec
}

func (f *fakeLauncher) LaunchWorker(_ context.Context, spec k8s.LaunchSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.launched = append(f.launched, launchRec{spec.SessionID, spec.Task, spec.AgentID})
	return "job-" + spec.SessionID, nil
}

func (f *fakeLauncher) recs() []launchRec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]launchRec(nil), f.launched...)
}

// Multi-agent DAG: B depends on A. Scheduler must run A first, hand A's result to
// B, then mark the work complete.
func TestSchedulerDAG(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()

	workID, err := st.CreateLoop(ctx, store.DefaultWorkspaceID, "demo work")
	if err != nil {
		t.Fatal(err)
	}
	taskA, err := st.CreateTask(ctx, workID, "", "research the topic", nil)
	if err != nil {
		t.Fatal(err)
	}
	taskB, err := st.CreateTask(ctx, workID, "", "write a summary", []string{taskA})
	if err != nil {
		t.Fatal(err)
	}

	fl := &fakeLauncher{}
	sc := scheduler.New(st, fl)

	// start -> only A is ready (B waits on A)
	if err := sc.StartLoop(ctx, workID); err != nil {
		t.Fatal(err)
	}
	recs := fl.recs()
	if len(recs) != 1 || !strings.Contains(recs[0].task, "research") {
		t.Fatalf("expected only A launched, got %+v", recs)
	}

	// simulate A finishing with a result, then notify the scheduler
	aSession := recs[0].sessionID
	if err := st.AppendEvent(ctx, &pb.Event{SessionId: aSession, Seq: 1, Type: "TaskCompleted",
		Payload: `{"summary":"topic facts gathered"}`, Ts: 1}); err != nil {
		t.Fatal(err)
	}
	sc.OnSessionTerminal(ctx, aSession, "completed")

	// now B should launch, with A's result handed down as context
	recs = fl.recs()
	if len(recs) != 2 {
		t.Fatalf("expected A+B launched, got %d", len(recs))
	}
	if !strings.Contains(recs[1].task, "write a summary") || !strings.Contains(recs[1].task, "topic facts gathered") {
		t.Fatalf("B task missing upstream context: %q", recs[1].task)
	}

	// finish B -> work completes
	bSession := recs[1].sessionID
	if err := st.AppendEvent(ctx, &pb.Event{SessionId: bSession, Seq: 1, Type: "TaskCompleted",
		Payload: `{"summary":"done"}`, Ts: 1}); err != nil {
		t.Fatal(err)
	}
	sc.OnSessionTerminal(ctx, bSession, "completed")

	work, err := st.GetLoop(ctx, workID)
	if err != nil {
		t.Fatal(err)
	}
	if work.Status != "completed" {
		t.Fatalf("work status = %q, want completed", work.Status)
	}
	_ = taskB
}
