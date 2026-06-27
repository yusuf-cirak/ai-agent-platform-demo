package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"aapcp/internal/store"
)

// report is autonomous status reporting: gather org state (read-model over
// events) into facts, then have the LLM summarize them. Keyless dev returns the
// facts directly. "What's the status?" answered from the same event store.
func (a *API) report(w http.ResponseWriter, r *http.Request) {
	rows, err := a.store.ListSessionsEnriched(r.Context(), store.DefaultOrgID, 1000)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var running, completed, failed, tokens int
	var cost float64
	byAgent := map[string]int{}
	for _, s := range rows {
		switch s.Status {
		case "running":
			running++
		case "completed":
			completed++
		case "failed":
			failed++
		}
		tokens += s.PromptTokens + s.CompletionTokens
		cost += costUSD(s.Model, s.PromptTokens, s.CompletionTokens)
		if s.AgentName != "" {
			byAgent[s.AgentName]++
		}
	}
	var agents []string
	for n, c := range byAgent {
		agents = append(agents, fmt.Sprintf("%s (%d)", n, c))
	}
	facts := fmt.Sprintf(
		"Sessions: %d total, %d running, %d completed, %d failed.\nTokens: %d. Cost: $%.4f.\nAgents active: %s.",
		len(rows), running, completed, failed, tokens, cost, strings.Join(agents, ", "))

	summary := facts
	if llm := llmSummarize(r.Context(), facts); llm != "" {
		summary = llm
	}
	writeJSON(w, http.StatusOK, map[string]any{"summary": summary, "facts": facts})
}

// llmSummarize asks the LiteLLM proxy to summarize the facts; "" if no proxy.
func llmSummarize(ctx context.Context, facts string) string {
	url := os.Getenv("LITELLM_URL")
	if url == "" {
		return ""
	}
	body, _ := json.Marshal(map[string]any{
		"model": getenv("LLM_MODEL", "claude"),
		"messages": []map[string]string{
			{"role": "system", "content": "You are an ops analyst. Summarize the org's agent activity in 2-3 sentences."},
			{"role": "user", "content": facts},
		},
	})
	req, _ := http.NewRequestWithContext(ctx, "POST", url+"/chat/completions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+getenv("LITELLM_API_KEY", "sk-noauth"))
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var out struct {
		Choices []struct {
			Message struct{ Content string } `json:"message"`
		} `json:"choices"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) != nil || len(out.Choices) == 0 {
		return ""
	}
	return out.Choices[0].Message.Content
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
