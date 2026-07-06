package api

import "testing"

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
