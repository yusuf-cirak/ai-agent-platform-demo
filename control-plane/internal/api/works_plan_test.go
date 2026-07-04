package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"aapcp/internal/planner"
)

// planWork should 422 when no ChatFn/LiteLLM is available (fail-closed-soft).
func TestPlanWorkFailClosedNoChat(t *testing.T) {
	a := &API{} // planChat nil, no LITELLM_URL
	req := httptest.NewRequest("POST", "/loops/w1/plan", strings.NewReader(`{"goal":"x"}`))
	req.SetPathValue("id", "w1")
	rec := httptest.NewRecorder()
	a.planWork(rec, req)
	if rec.Code != 422 {
		t.Fatalf("want 422 fail-closed, got %d", rec.Code)
	}
}

// buildPlannedTasks maps planner output -> store.NewTask (pure helper, no DB).
func TestBuildPlannedTasks(t *testing.T) {
	in := []planner.PlannedTask{
		{Key: "t1", Title: "a", AgentID: "a1", DependsOn: nil},
		{Key: "t2", Title: "b", AgentID: "a2", DependsOn: []string{"t1"}},
	}
	out := buildPlannedTasks(in)
	if len(out) != 2 || out[1].Key != "t2" || out[1].DependsOn[0] != "t1" || out[1].AgentID != "a2" {
		t.Fatalf("mapping wrong: %+v", out)
	}
}
