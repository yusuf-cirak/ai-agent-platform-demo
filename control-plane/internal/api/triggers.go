package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"aapcp/internal/auth"
	"aapcp/internal/triggers"

	"github.com/google/uuid"
)

// LaunchTriggerSession launches a session for an agent with a task (used by the cron engine
// and the webhook endpoint). Exported so the engine can call it.
//
// Triggers/webhooks carry no authenticated user context, so we derive the tenant scope from
// the agent itself and inject it — otherwise auth.Scope(ctx) is empty and workspace-scoped
// resolution (BYOK provider keys) can't find the workspace's key, and governance settings
// key off the wrong org. Fails closed if the agent can't be loaded.
func (a *API) LaunchTriggerSession(ctx context.Context, agentID, task string) (string, error) {
	ag, err := a.store.GetAgent(ctx, agentID)
	if err != nil || ag == nil {
		return "", fmt.Errorf("trigger: load agent %s: %w", agentID, err)
	}
	if blocked, reason := promptJunk(task); blocked {
		return "", fmt.Errorf("guardrail blocked the trigger task: %s", reason)
	}
	ctx = auth.With(ctx, auth.Ctx{OrgID: ag.OrgID, WorkspaceID: ag.WorkspaceID, Role: "system"})
	settings, _ := a.store.GetSettings(ctx, ag.OrgID)
	return a.launchSession(ctx, "trigger", task, agentID, false, settings)
}

func (a *API) listTriggers(w http.ResponseWriter, r *http.Request) {
	ts, err := a.store.ListTriggers(r.Context(), auth.Scope(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, ts)
}

func (a *API) createTrigger(w http.ResponseWriter, r *http.Request) {
	var b struct {
		AgentID      string `json:"agent_id"`
		Name         string `json:"name"`
		Kind         string `json:"kind"`
		Spec         string `json:"spec"`
		TaskTemplate string `json:"task_template"`
		// connector-poll triggers:
		ConnectorID string         `json:"connector_id"`
		Slug        string         `json:"slug"`
		TriggerName string         `json:"trigger_name"`
		Params      map[string]any `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	var next time.Time
	secret := ""
	switch b.Kind {
	case "cron":
		if next = triggers.NextRun(b.Spec, time.Now()); next.IsZero() {
			http.Error(w, "invalid cron spec (try '*/5 * * * *' or '@every 1m')", http.StatusBadRequest)
			return
		}
	case "webhook":
		if b.Spec != "" {
			http.Error(w, "spec must be empty for webhook triggers", http.StatusBadRequest)
			return
		}
		secret = strings.ReplaceAll(uuid.NewString(), "-", "")
	case "connector":
		// poll a connector on a schedule (spec = cron interval); config packed into task_template
		if next = triggers.NextRun(b.Spec, time.Now()); next.IsZero() {
			http.Error(w, "connector trigger needs a poll schedule (e.g. '@every 5m')", http.StatusBadRequest)
			return
		}
		if b.ConnectorID == "" || b.Slug == "" || b.TriggerName == "" {
			http.Error(w, "connector_id, slug, trigger_name required", http.StatusBadRequest)
			return
		}
		// IDOR guard: the connector must belong to the caller's workspace (never trust a body id).
		owned := false
		if servers, err := a.store.ListConnectors(r.Context(), auth.Scope(r.Context())); err == nil {
			for _, s := range servers {
				if s.ID == b.ConnectorID {
					owned = true
					break
				}
			}
		}
		if !owned {
			http.Error(w, "connector not found", http.StatusNotFound)
			return
		}
		cfg := connTriggerConfig{ConnectorID: b.ConnectorID, Slug: b.Slug, TriggerName: b.TriggerName,
			OrgID: auth.OrgID(r.Context()), Params: b.Params, Task: b.TaskTemplate}
		cj, _ := json.Marshal(cfg)
		b.TaskTemplate = string(cj)
	default:
		http.Error(w, "kind must be 'cron', 'webhook' or 'connector'", http.StatusBadRequest)
		return
	}
	id, err := a.store.CreateTrigger(r.Context(), auth.Scope(r.Context()), b.AgentID, b.Name, b.Kind, b.Spec, b.TaskTemplate, secret, next)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id, "secret": secret})
}

func (a *API) deleteTrigger(w http.ResponseWriter, r *http.Request) {
	ok, err := a.store.DeleteTrigger(r.Context(), r.PathValue("id"), auth.Scope(r.Context()))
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

func (a *API) toggleTrigger(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Enabled bool   `json:"enabled"`
		Spec    string `json:"spec"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	var next time.Time
	if b.Enabled && b.Spec != "" { // re-enabling a cron -> schedule the next fire
		next = triggers.NextRun(b.Spec, time.Now())
	}
	ok, err := a.store.SetTriggerEnabled(r.Context(), r.PathValue("id"), auth.Scope(r.Context()), b.Enabled, next)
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

// webhook: POST /hooks/{secret} — an inbound event fires the bound agent. Public but
// secret-gated. The request body fills {{body}} in the task template.
func (a *API) webhook(w http.ResponseWriter, r *http.Request) {
	agentID, tmpl, ok := a.store.TriggerBySecret(r.Context(), r.PathValue("secret"))
	if !ok {
		http.Error(w, "unknown or disabled webhook", http.StatusNotFound)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	task := strings.ReplaceAll(tmpl, "{{body}}", string(body))
	if task == "" {
		task = string(body)
	}
	sid, err := a.LaunchTriggerSession(r.Context(), agentID, task)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"session_id": sid})
}
