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

	"aapcp/internal/auth"
)

// report is autonomous status reporting: gather org state (read-model over
// events) into facts, then have the LLM summarize them. Keyless dev returns the
// facts directly. "What's the status?" answered from the same event store.
func (a *API) report(w http.ResponseWriter, r *http.Request) {
	rows, err := a.store.ListSessionsEnriched(r.Context(), auth.OrgID(r.Context()), 1000)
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

	// optional {question} (single-turn) or {messages:[{role,content}]} (multi-turn):
	// an overseer Q&A over the org facts, not just a fixed summary. Both are back-compat.
	var body struct {
		Question string    `json:"question"`
		Messages []chatMsg `json:"messages"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	summary := facts
	if llm := a.llmSummarize(r.Context(), facts, body.Question, body.Messages); llm != "" {
		summary = llm
	}
	// summary: back-compat for existing callers; reply: same text for the multi-turn UI.
	writeJSON(w, http.StatusOK, map[string]any{"summary": summary, "facts": facts, "reply": summary})
}

// chatMsg is one turn in a multi-turn assistant conversation.
type chatMsg struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// llmSummarize asks the LiteLLM proxy to summarize the facts, or to answer a specific
// question grounded in them; "" if no proxy.
func (a *API) llmSummarize(ctx context.Context, facts, question string, history []chatMsg) string {
	url := os.Getenv("LITELLM_URL")
	if url == "" {
		return ""
	}
	system := "You are an ops analyst for an org of AI agents. The facts below are the live state. "
	var msgs []map[string]string
	if len(history) > 0 {
		// multi-turn: facts as a grounding system message, then the conversation.
		system += "Answer the operator grounded ONLY in these facts; be concise; say so if the facts don't cover it.\n\nFACTS:\n" + facts
		msgs = append(msgs, map[string]string{"role": "system", "content": system})
		for _, m := range history {
			msgs = append(msgs, map[string]string{"role": m.Role, "content": m.Content})
		}
	} else {
		// single-turn (back-compat): unchanged system+user shape.
		user := facts
		if question != "" {
			system += "Answer the operator's question grounded ONLY in these facts; be concise; say so if the facts don't cover it."
			user = "FACTS:\n" + facts + "\n\nQUESTION: " + question
		} else {
			system += "Summarize the org's agent activity in 2-3 sentences."
		}
		msgs = []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		}
	}
	opsM, opsCred := a.tenantOpsModel(ctx, auth.OrgID(ctx))
	payload := map[string]any{
		"model":    opsM,
		"messages": msgs,
	}
	if opsCred.APIKey != "" {
		payload["api_key"] = opsCred.APIKey
	}
	reqBody, _ := json.Marshal(payload)
	req, _ := http.NewRequestWithContext(ctx, "POST", url+"/chat/completions", bytes.NewReader(reqBody))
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
