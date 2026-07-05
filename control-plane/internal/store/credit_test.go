package store

import "testing"

func TestTokenCostUSD(t *testing.T) {
	// exact match
	if got := TokenCostUSD("gpt-4o-mini", 1_000_000, 0); got != 0.15 {
		t.Errorf("gpt-4o-mini input: want 0.15, got %v", got)
	}
	// longest-prefix: claude-haiku-4-5 -> "claude"
	if got := TokenCostUSD("claude-haiku-4-5", 1_000_000, 0); got != 3.0 {
		t.Errorf("claude-haiku prefix: want 3.0, got %v", got)
	}
	// BYOK models are free (user's own key) — and gemini-byok must NOT match the "gemini" price
	for _, m := range []string{"gemini-byok", "groq-byok", "cerebras", "mistral", "openrouter", "pollinations"} {
		if got := TokenCostUSD(m, 1_000_000, 1_000_000); got != 0 {
			t.Errorf("%s should be 0 cost, got %v", m, got)
		}
	}
	// unknown model -> default {1,3}
	if got := TokenCostUSD("mystery", 1_000_000, 1_000_000); got != 4.0 {
		t.Errorf("unknown default: want 4.0, got %v", got)
	}
}
