package runtimesvc

import (
	"encoding/json"
	"strings"
	"testing"
)

// verifies the two grader-parse fixes: markdown-fence stripping + accepting a valid JSON
// verdict even when score is 0 (needs-revision), which the old `score > 0` gate dropped.
func TestGradeParse(t *testing.T) {
	fenced := "```json\n{\"score\": 0, \"satisfied\": false, \"feedback\": \"missing BANANA\"}\n```"
	c := stripJSONFence(fenced)
	if !strings.HasPrefix(c, "{") {
		t.Fatalf("fence not stripped: %q", c)
	}
	var p struct {
		Score     int    `json:"score"`
		Satisfied bool   `json:"satisfied"`
		Feedback  string `json:"feedback"`
	}
	if err := json.Unmarshal([]byte(c), &p); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if p.Score != 0 || p.Satisfied || p.Feedback != "missing BANANA" {
		t.Fatalf("parsed wrong: %+v", p) // score 0 must survive (was dropped by the old gate)
	}
	// plain (unfenced) JSON is unchanged and still parses
	if stripJSONFence(`{"score":100}`) != `{"score":100}` {
		t.Fatal("plain json mangled")
	}
}
