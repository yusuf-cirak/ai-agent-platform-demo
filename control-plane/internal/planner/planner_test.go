package planner

import (
	"context"
	"testing"
)

func fakeChat(out string) ChatFn {
	return func(ctx context.Context, prompt string) (string, error) { return out, nil }
}

var agents = []AgentInfo{{ID: "a1", Name: "Researcher", Soul: "digs"}, {ID: "a2", Name: "Writer", Soul: "writes"}}

func TestPlanHappyFenced(t *testing.T) {
	out := "```json\n{\"tasks\":[" +
		"{\"key\":\"t1\",\"title\":\"research\",\"agent\":\"Researcher\",\"depends_on\":[]}," +
		"{\"key\":\"t2\",\"title\":\"write\",\"agent\":\"Writer\",\"depends_on\":[\"t1\"]}]}\n```"
	tasks, err := Plan(context.Background(), "goal", agents, fakeChat(out))
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(tasks) != 2 {
		t.Fatalf("want 2 tasks, got %d", len(tasks))
	}
	if tasks[0].Key != "t1" || tasks[0].AgentID != "a1" {
		t.Errorf("t1 resolve wrong: %+v", tasks[0])
	}
	if len(tasks[1].DependsOn) != 1 || tasks[1].DependsOn[0] != "t1" {
		t.Errorf("t2 depends_on wrong: %+v", tasks[1].DependsOn)
	}
}

func TestPlanUnknownAgentFallsBackToFirst(t *testing.T) {
	out := `{"tasks":[{"key":"t1","title":"x","agent":"Ghost","depends_on":[]}]}`
	tasks, err := Plan(context.Background(), "g", agents, fakeChat(out))
	if err != nil {
		t.Fatal(err)
	}
	if tasks[0].AgentID != "a1" { // first scoped agent
		t.Errorf("want fallback a1, got %s", tasks[0].AgentID)
	}
}

func TestPlanEmptyTasksErrors(t *testing.T) {
	if _, err := Plan(context.Background(), "g", agents, fakeChat(`{"tasks":[]}`)); err == nil {
		t.Fatal("want error on empty tasks")
	}
}

func TestPlanCapExceeded(t *testing.T) {
	out := `{"tasks":[`
	for i := 0; i < 21; i++ {
		if i > 0 {
			out += ","
		}
		out += `{"key":"k` + string(rune('a'+i)) + `","title":"t","agent":"Researcher","depends_on":[]}`
	}
	out += `]}`
	if _, err := Plan(context.Background(), "g", agents, fakeChat(out)); err == nil {
		t.Fatal("want error over cap")
	}
}

func TestPlanCycleRejected(t *testing.T) {
	out := `{"tasks":[{"key":"t1","title":"a","agent":"Researcher","depends_on":["t2"]},` +
		`{"key":"t2","title":"b","agent":"Writer","depends_on":["t1"]}]}`
	if _, err := Plan(context.Background(), "g", agents, fakeChat(out)); err == nil {
		t.Fatal("want cycle error")
	}
}

func TestPlanDanglingDepRejected(t *testing.T) {
	out := `{"tasks":[{"key":"t1","title":"a","agent":"Researcher","depends_on":["ghost"]}]}`
	if _, err := Plan(context.Background(), "g", agents, fakeChat(out)); err == nil {
		t.Fatal("want dangling-dep error")
	}
}

func TestPlanNoAgentsErrors(t *testing.T) {
	out := `{"tasks":[{"key":"t1","title":"a","agent":"X","depends_on":[]}]}`
	if _, err := Plan(context.Background(), "g", nil, fakeChat(out)); err == nil {
		t.Fatal("want error when org has no agents")
	}
}

func TestPlanBadJSONErrors(t *testing.T) {
	if _, err := Plan(context.Background(), "g", agents, fakeChat("not json at all")); err == nil {
		t.Fatal("want parse error")
	}
}
