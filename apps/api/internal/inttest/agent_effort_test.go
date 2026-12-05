package inttest

import (
	"context"
	"testing"

	"aapcp/internal/store"
)

// reasoning_effort round-trips through create / get / update / list.
func TestAgentReasoningEffortRoundTrip(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()

	id, err := st.CreateAgent(ctx, store.DefaultWorkspaceID, store.AgentInput{Name: "effort-test", ReasoningEffort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteAgent(ctx, id)
	if a, err := st.GetAgent(ctx, id); err != nil || a.ReasoningEffort != "low" {
		t.Fatalf("get after create: %+v %v", a, err)
	}
	if err := st.UpdateAgent(ctx, id, store.AgentInput{Name: "effort-test", ReasoningEffort: "high"}); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListAgents(ctx, store.DefaultWorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if a.ID == id && a.ReasoningEffort != "high" {
			t.Fatalf("list after update: got %q", a.ReasoningEffort)
		}
	}
}
