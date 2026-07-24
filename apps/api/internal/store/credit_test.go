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
	// tier aliases MUST carry their resolved model's price (else budget undercounts). smart -> claude {3,15};
	// cheap/fast/auto -> groq-llama {0.59,0.79}.
	for _, tc := range []struct {
		alias string
		in    float64
	}{{"smart", 3.0}, {"cheap", 0.59}, {"fast", 0.59}, {"auto", 0.59}} {
		if got := TokenCostUSD(tc.alias, 1_000_000, 0); got != tc.in {
			t.Errorf("alias %s input price: want %v, got %v", tc.alias, tc.in, got)
		}
	}
}

func TestUsageCostUSD(t *testing.T) {
	// when the event carries LiteLLM's real response_cost, use it (works for ANY model name)
	if got := usageCostUSD("deepseek/deepseek-chat", 1000, 500, 0.0123); got != 0.0123 {
		t.Fatalf("should use response_cost, got %v", got)
	}
	// no response_cost -> fall back to the token price table
	if got := usageCostUSD("gpt-4o-mini", 1_000_000, 0, 0); got != 0.15 {
		t.Fatalf("no response_cost -> TokenCostUSD, want 0.15, got %v", got)
	}
}
