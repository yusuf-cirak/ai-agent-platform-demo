package api

import "testing"

func TestGroupModels(t *testing.T) {
	ids := []string{"gemini/gemini-2.5-flash", "gemini/gemini-2.0-flash", "groq/llama-3.3-70b", "deepseek/deepseek-chat"}
	hasKey := func(prov string) bool { return prov == "gemini" || prov == "groq" } // tenant lacks deepseek
	groups := groupModels(ids, hasKey)
	if len(groups) != 2 {
		t.Fatalf("want 2 keyed groups (gemini, groq), got %d: %+v", len(groups), groups)
	}
	var gem *modelGroup
	for i := range groups {
		if groups[i].Provider == "gemini" {
			gem = &groups[i]
		}
	}
	// models are sorted by short name, so 2.0 sorts before 2.5
	if gem == nil || len(gem.Models) != 2 || gem.Models[0].ID != "gemini/gemini-2.0-flash" || gem.Models[0].Name != "gemini-2.0-flash" {
		t.Fatalf("gemini group wrong: %+v", gem)
	}
	if gem.Icon == "" || gem.Label == "" {
		t.Fatalf("group needs icon+label: %+v", gem)
	}
}
