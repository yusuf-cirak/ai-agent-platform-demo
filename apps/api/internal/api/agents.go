package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"aapcp/internal/auth"
	"aapcp/internal/provider"
	"aapcp/internal/store"
)

// hexColor allows only "#rgb".."#rrggbbaa"; anything else (incl. CSS-injection
// payloads like `#000" onload=`) is rejected to "" since color is rendered into a
// style="background:.." attribute on the UI.
var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{3,8}$`)

func sanitizeColor(c string) string {
	if hexColor.MatchString(c) {
		return c
	}
	return ""
}

// sanitizeIcon keeps a short emoji-ish token and strips markup-significant chars
// (defense in depth; the UI also escapes it).
func sanitizeIcon(s string) string {
	s = strings.NewReplacer("<", "", ">", "", "&", "", `"`, "", "'", "").Replace(s)
	if r := []rune(s); len(r) > 4 {
		return string(r[:4])
	}
	return s
}

// agentBody is the create/update payload (name + prompt + model + bindings).
type agentBody struct {
	Name         string   `json:"name"`
	SystemPrompt string   `json:"system_prompt"`
	Model        string   `json:"model"`
	ReasoningEffort string `json:"reasoning_effort"`
	Color        string   `json:"color"`
	Icon         string   `json:"icon"`
	Soul         string   `json:"soul"`
	GroupID      string   `json:"group_id"`
	Tools        []string `json:"tools"`
	Knowledge    []string `json:"knowledge"`
	Connectors   []string `json:"connectors"`
	Skills       []string `json:"skills"`
}

func (b agentBody) input() store.AgentInput {
	return store.AgentInput{Name: b.Name, SystemPrompt: b.SystemPrompt, Model: b.Model,
		Color: sanitizeColor(b.Color), Icon: sanitizeIcon(b.Icon), Soul: b.Soul, GroupID: b.GroupID,
		ReasoningEffort: b.ReasoningEffort}
}

// reasoningEfforts is the allowlist for an agent's reasoning_effort ("" = provider default).
// The value is forwarded verbatim to the LLM request, so nothing else is accepted.
var reasoningEfforts = map[string]bool{"": true, "minimal": true, "low": true, "medium": true, "high": true}

// aliasModels are bare (no-provider) ids that always route via LiteLLM config (tiers/keyless).
var aliasModels = map[string]bool{"": true, "auto": true, "cheap": true, "fast": true, "smart": true, "local": true, "pollinations": true}

// validAgentModel accepts an alias, or a provider/model whose provider the tenant has a key for.
// The client is untrusted, so the server re-enforces this instead of accepting any string.
func validAgentModel(model string, hasKey func(prov string) bool) bool {
	if aliasModels[model] {
		return true
	}
	prov := provider.ProviderOf(model)
	return prov != "" && hasKey(prov)
}

// agentExists reports whether an agent id resolves (empty = platform default, allowed).
func (a *API) agentExists(ctx context.Context, id string) bool {
	if id == "" {
		return true
	}
	_, err := a.store.GetAgent(ctx, id)
	return err == nil
}

func idSet[T any](xs []T, id func(T) string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[id(x)] = true
	}
	return m
}

// validateAgent re-enforces every UI constraint server-side: model allowlist + that each
// referenced id (group + knowledge/connector/skill bindings) actually exists in the org.
func (a *API) validateAgent(ctx context.Context, b agentBody) error {
	hasKey := func(prov string) bool {
		_, ok := a.store.OrgSecretValue(ctx, auth.OrgID(ctx), "byok:"+prov)
		return ok
	}
	if !validAgentModel(b.Model, hasKey) {
		return fmt.Errorf("model %q: unknown, or no API key for its provider — add the key on the Providers page", b.Model)
	}
	if !reasoningEfforts[b.ReasoningEffort] {
		return fmt.Errorf("reasoning_effort %q: must be one of minimal, low, medium, high (or empty)", b.ReasoningEffort)
	}
	if b.GroupID != "" {
		gs, err := a.store.ListGroups(ctx, auth.Scope(ctx))
		if err != nil {
			return err
		}
		if !idSet(gs, func(g store.AgentGroup) string { return g.ID })[b.GroupID] {
			return fmt.Errorf("unknown group_id %q", b.GroupID)
		}
	}
	if len(b.Knowledge) > 0 {
		kbs, err := a.store.ListKBs(ctx, auth.Scope(ctx))
		if err != nil {
			return err
		}
		set := idSet(kbs, func(k store.KB) string { return k.ID })
		for _, id := range b.Knowledge {
			if !set[id] {
				return fmt.Errorf("unknown knowledge id %q", id)
			}
		}
	}
	if len(b.Connectors) > 0 {
		ms, err := a.store.ListConnectors(ctx, auth.Scope(ctx))
		if err != nil {
			return err
		}
		set := idSet(ms, func(m store.Connector) string { return m.ID })
		for _, id := range b.Connectors {
			if !set[id] {
				return fmt.Errorf("unknown connector id %q", id)
			}
		}
	}
	if len(b.Skills) > 0 {
		sk, err := a.store.ListSkills(ctx, auth.Scope(ctx))
		if err != nil {
			return err
		}
		set := idSet(sk, func(s store.Skill) string { return s.ID })
		for _, id := range b.Skills {
			if !set[id] {
				return fmt.Errorf("unknown skill id %q", id)
			}
		}
	}
	return nil
}

func (a *API) listAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := a.store.ListAgents(r.Context(), auth.Scope(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if agents == nil {
		agents = []store.Agent{}
	}
	writeJSON(w, http.StatusOK, agents)
}

func (a *API) createAgent(w http.ResponseWriter, r *http.Request) {
	var b agentBody
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	if err := a.validateAgent(r.Context(), b); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	id, err := a.store.CreateAgent(r.Context(), auth.Scope(r.Context()), b.input())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := a.applyBindings(r, id, b); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (a *API) getAgent(w http.ResponseWriter, r *http.Request) {
	ag, err := a.store.GetAgent(r.Context(), r.PathValue("id"))
	if err != nil || ag == nil || ag.WorkspaceID != auth.Scope(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, ag)
}

func (a *API) updateAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ag, err := a.store.GetAgent(r.Context(), id)
	if err != nil || ag == nil || ag.WorkspaceID != auth.Scope(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	var b agentBody
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	if err := a.validateAgent(r.Context(), b); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := a.store.UpdateAgent(r.Context(), id, b.input()); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := a.applyBindings(r, id, b); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}

func (a *API) deleteAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ag, err := a.store.GetAgent(r.Context(), id)
	if err != nil || ag == nil || ag.WorkspaceID != auth.Scope(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err := a.store.DeleteAgent(r.Context(), id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) applyBindings(r *http.Request, id string, b agentBody) error {
	if err := a.store.SetAgentTools(r.Context(), id, b.Tools); err != nil {
		return err
	}
	if err := a.store.SetAgentKnowledge(r.Context(), id, b.Knowledge); err != nil {
		return err
	}
	if err := a.store.SetAgentConnectors(r.Context(), id, b.Connectors); err != nil {
		return err
	}
	return a.store.SetAgentSkills(r.Context(), id, b.Skills)
}
