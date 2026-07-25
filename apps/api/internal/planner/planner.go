// Package planner turns a Work goal into a task DAG via a single LiteLLM call.
// It mirrors runtimesvc.GradeOutcome (CP-side LLM, structured JSON) — no worker pod.
package planner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const maxTasks = 20

// AgentInfo is one assignable agent, scoped to the caller's workspace.
type AgentInfo struct {
	ID   string
	Name string
	Soul string
}

// PlannedTask is a validated task. DependsOn holds task Keys (not IDs); the caller
// maps keys->IDs at insert time. AgentID is already resolved (or the fallback agent).
type PlannedTask struct {
	Key       string
	Title     string
	AgentID   string
	DependsOn []string
}

// ChatFn is the LLM seam: given a prompt, return the raw model text. Tests inject a fake.
type ChatFn func(ctx context.Context, prompt string) (string, error)

const systemPrompt = "You are a project planner for an autonomous multi-agent org. Break the GOAL " +
	"into an ordered DAG of concrete tasks. Assign each task to the best-fit agent by name from the " +
	"AGENTS list. Reply ONLY as JSON, no prose:\n" +
	`{"tasks":[{"key":"t1","title":"<imperative task>","agent":"<agent name>","depends_on":["<key>",...]}]}` +
	"\nRules: keys are unique short ids; depends_on references only other keys in this list; keep it a DAG " +
	"(no cycles); at most 20 tasks; a task with no prerequisites has depends_on: []."

// Plan calls the LLM, parses and validates the DAG, and resolves agent names to IDs.
// Fail-closed: any malformed/empty/over-cap/cyclic/dangling plan returns an error.
func Plan(ctx context.Context, goal string, agents []AgentInfo, chat ChatFn) ([]PlannedTask, error) {
	if len(agents) == 0 {
		return nil, fmt.Errorf("no agents in workspace to assign tasks to")
	}
	byName := make(map[string]string, len(agents))
	for _, a := range agents {
		byName[strings.ToLower(strings.TrimSpace(a.Name))] = a.ID
	}
	fallbackID := agents[0].ID

	var ab strings.Builder
	for _, a := range agents {
		fmt.Fprintf(&ab, "- %s: %s\n", a.Name, a.Soul)
	}
	prompt := "AGENTS:\n" + ab.String() + "\nGOAL:\n" + goal

	raw, err := chat(ctx, prompt)
	if err != nil {
		return nil, fmt.Errorf("planner llm call: %w", err)
	}
	c := stripJSONFence(raw)
	if !strings.HasPrefix(c, "{") {
		return nil, fmt.Errorf("planner: model did not return a JSON plan (got %.120q) — check the ops model / LiteLLM", c)
	}
	var parsed struct {
		Tasks []struct {
			Key       string   `json:"key"`
			Title     string   `json:"title"`
			Agent     string   `json:"agent"`
			DependsOn []string `json:"depends_on"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(c), &parsed); err != nil {
		return nil, fmt.Errorf("planner: bad JSON: %w", err)
	}
	if len(parsed.Tasks) == 0 {
		return nil, fmt.Errorf("planner: no tasks produced")
	}
	if len(parsed.Tasks) > maxTasks {
		return nil, fmt.Errorf("planner: %d tasks exceeds cap %d", len(parsed.Tasks), maxTasks)
	}

	keys := make(map[string]bool, len(parsed.Tasks))
	for _, t := range parsed.Tasks {
		if strings.TrimSpace(t.Key) == "" || strings.TrimSpace(t.Title) == "" {
			return nil, fmt.Errorf("planner: task missing key or title")
		}
		if keys[t.Key] {
			return nil, fmt.Errorf("planner: duplicate key %q", t.Key)
		}
		keys[t.Key] = true
	}

	out := make([]PlannedTask, 0, len(parsed.Tasks))
	for _, t := range parsed.Tasks {
		for _, dep := range t.DependsOn {
			if !keys[dep] {
				return nil, fmt.Errorf("planner: task %q depends on unknown key %q", t.Key, dep)
			}
		}
		agentID, ok := byName[strings.ToLower(strings.TrimSpace(t.Agent))]
		if !ok {
			agentID = fallbackID
		}
		out = append(out, PlannedTask{Key: t.Key, Title: t.Title, AgentID: agentID, DependsOn: t.DependsOn})
	}
	if err := checkAcyclic(out); err != nil {
		return nil, err
	}
	return out, nil
}

// checkAcyclic runs Kahn's algorithm; a non-empty remainder means a cycle.
func checkAcyclic(tasks []PlannedTask) error {
	indeg := make(map[string]int, len(tasks))
	for _, t := range tasks {
		if _, ok := indeg[t.Key]; !ok {
			indeg[t.Key] = 0
		}
	}
	edges := make(map[string][]string) // dep -> dependents
	for _, t := range tasks {
		for _, dep := range t.DependsOn {
			edges[dep] = append(edges[dep], t.Key)
			indeg[t.Key]++
		}
	}
	queue := []string{}
	for k, d := range indeg {
		if d == 0 {
			queue = append(queue, k)
		}
	}
	seen := 0
	for len(queue) > 0 {
		k := queue[0]
		queue = queue[1:]
		seen++
		for _, dep := range edges[k] {
			indeg[dep]--
			if indeg[dep] == 0 {
				queue = append(queue, dep)
			}
		}
	}
	if seen != len(tasks) {
		return fmt.Errorf("planner: task graph has a cycle")
	}
	return nil
}

// stripJSONFence removes a leading ```json / ``` fence (duplicated from runtimesvc; tiny).
func stripJSONFence(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(s, "```json")
		s = strings.TrimPrefix(s, "```")
		if i := strings.LastIndex(s, "```"); i >= 0 {
			s = s[:i]
		}
	}
	return strings.TrimSpace(s)
}

// NewLiteLLMChat returns a ChatFn that POSTs to a LiteLLM proxy (mirrors GradeOutcome).
// NewLiteLLMChat builds a planner chat fn. apiKey is the LiteLLM proxy bearer; providerKey (when
// non-empty) is the tenant's BYOK provider key, sent in the body's api_key field (LiteLLM
// clientside auth) so a BYOK ops model routes with the tenant's key.
func NewLiteLLMChat(url, model, apiKey, providerKey string) ChatFn {
	return func(ctx context.Context, prompt string) (string, error) {
		payload := map[string]any{
			"model": model,
			"messages": []map[string]string{
				{"role": "system", "content": systemPrompt},
				{"role": "user", "content": prompt},
			},
		}
		if providerKey != "" {
			payload["api_key"] = providerKey
		}
		body, _ := json.Marshal(payload)
		req, _ := http.NewRequestWithContext(ctx, "POST", url+"/chat/completions", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+apiKey)
		resp, err := (&http.Client{Timeout: 45 * time.Second}).Do(req)
		if err != nil {
			return "", fmt.Errorf("LiteLLM proxy unreachable at %s — is LiteLLM running? (%w)", url, err)
		}
		defer resp.Body.Close()
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", fmt.Errorf("LiteLLM returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
		}
		var out struct {
			Choices []struct {
				Message struct{ Content string } `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(respBody, &out); err != nil || len(out.Choices) == 0 {
			return "", fmt.Errorf("planner: empty/invalid LLM response: %.200s", strings.TrimSpace(string(respBody)))
		}
		return out.Choices[0].Message.Content, nil
	}
}
