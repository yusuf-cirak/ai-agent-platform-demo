package api

import "testing"

func TestReasoningEffortAllowlist(t *testing.T) {
	for _, ok := range []string{"", "minimal", "low", "medium", "high"} {
		if !reasoningEfforts[ok] {
			t.Errorf("%q should be accepted", ok)
		}
	}
	for _, bad := range []string{"HIGH", "max", "high\",\"api_key\":\"x", " low"} {
		if reasoningEfforts[bad] {
			t.Errorf("%q must be rejected", bad)
		}
	}
	// validateAgent rejects before touching any other lookup (model "" is always valid)
	a := &API{store: &fakeAgentStore{}}
	if err := a.validateAgent(t.Context(), agentBody{ReasoningEffort: "max"}); err == nil {
		t.Fatal("validateAgent must reject an unknown reasoning_effort")
	}
}

func TestValidAgentModel(t *testing.T) {
	hasKey := func(prov string) bool { return prov == "gemini" }
	// alias always ok
	if !validAgentModel("cheap", hasKey) {
		t.Fatal("alias cheap should be valid")
	}
	if !validAgentModel("", hasKey) {
		t.Fatal("empty (platform default) should be valid")
	}
	// provider with a key ok
	if !validAgentModel("gemini/gemini-2.5-flash", hasKey) {
		t.Fatal("gemini model should be valid (tenant has key)")
	}
	// provider without a key rejected
	if validAgentModel("deepseek/deepseek-chat", hasKey) {
		t.Fatal("deepseek should be rejected (no tenant key)")
	}
}
