package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"

	"aapcp/internal/auth"
	"aapcp/internal/store"
)

// --- eval cases ---

func (a *API) listEvalCases(w http.ResponseWriter, r *http.Request) {
	cs, err := a.store.ListEvalCases(r.Context(), auth.Scope(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, cs)
}

func (a *API) createEvalCase(w http.ResponseWriter, r *http.Request) {
	var b struct {
		AgentID string `json:"agent_id"`
		Task    string `json:"task"`
		Rubric  string `json:"rubric"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Task == "" {
		http.Error(w, "task required", http.StatusBadRequest)
		return
	}
	if !a.agentExists(r.Context(), b.AgentID) {
		http.Error(w, "unknown agent_id", http.StatusBadRequest)
		return
	}
	id, err := a.store.CreateEvalCase(r.Context(), auth.Scope(r.Context()), b.AgentID, b.Task, b.Rubric)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (a *API) deleteEvalCase(w http.ResponseWriter, r *http.Request) {
	ok, err := a.store.DeleteEvalCase(r.Context(), r.PathValue("id"), auth.Scope(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// runEvals: POST /evals/run — launch a session per case (optionally filtered by ?agent=).
func (a *API) runEvals(w http.ResponseWriter, r *http.Request) {
	cases, err := a.store.ListEvalCases(r.Context(), auth.Scope(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	agent := r.URL.Query().Get("agent")
	settings, _ := a.store.GetSettings(r.Context(), auth.OrgID(r.Context()))
	launched := 0
	for _, c := range cases {
		if agent != "" && c.AgentID != agent {
			continue
		}
		sid, err := a.launchSession(r.Context(), "eval", c.Task, c.AgentID, false, settings)
		if err != nil {
			continue
		}
		if _, err := a.store.CreateEvalRun(r.Context(), c.ID, sid); err == nil {
			launched++
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]int{"launched": launched})
}

// getEvals: GET /evals — lazily LLM-judge any completed-but-unscored runs, then return all.
func (a *API) getEvals(w http.ResponseWriter, r *http.Request) {
	for _, p := range a.pendingEvals(r.Context()) {
		if score, verdict, ok := a.judge(r.Context(), p.Task, p.Rubric, p.Answer); ok {
			_ = a.store.ScoreEvalRun(r.Context(), p.RunID, score, verdict)
		}
	}
	cases, _ := a.store.ListEvalCases(r.Context(), auth.Scope(r.Context()))
	runs, _ := a.store.ListEvalRuns(r.Context(), auth.Scope(r.Context()))
	writeJSON(w, http.StatusOK, map[string]any{"cases": cases, "runs": runs})
}

func (a *API) pendingEvals(ctx context.Context) []store.PendingEval {
	p, _ := a.store.UnscoredCompleted(ctx, auth.Scope(ctx))
	return p
}

var scoreRe = regexp.MustCompile(`(?i)"?score"?\s*[:=]\s*(\d{1,3})`)

// judge asks the proxy LLM to score an answer 0-100 against the rubric. ok=false (skip)
// when no proxy or unparseable, leaving the run unscored for a later retry.
func (a *API) judge(ctx context.Context, task, rubric, answer string) (int, string, bool) {
	url := os.Getenv("LITELLM_URL")
	if url == "" || answer == "" {
		return 0, "", false
	}
	model, opsCred := a.tenantOpsModel(ctx, auth.OrgID(ctx))
	payload := map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": "You are a strict evaluator. Score the ANSWER from 0 to 100 " +
				"against the RUBRIC and TASK. Reply ONLY as JSON: {\"score\": <0-100>, \"verdict\": \"<one line>\"}."},
			{"role": "user", "content": "TASK: " + task + "\nRUBRIC: " + rubric + "\nANSWER: " + answer},
		},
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
		return 0, "", false
	}
	defer resp.Body.Close()
	var out struct {
		Choices []struct {
			Message struct{ Content string } `json:"message"`
		} `json:"choices"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) != nil || len(out.Choices) == 0 {
		return 0, "", false
	}
	content := out.Choices[0].Message.Content
	m := scoreRe.FindStringSubmatch(content)
	if m == nil {
		return 0, "", false
	}
	score, _ := strconv.Atoi(m[1])
	if score > 100 {
		score = 100
	}
	verdict := content
	var parsed struct {
		Verdict string `json:"verdict"`
	}
	if json.Unmarshal([]byte(content), &parsed) == nil && parsed.Verdict != "" {
		verdict = parsed.Verdict
	}
	return score, verdict, true
}
