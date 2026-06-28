package api

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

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
	Color        string   `json:"color"`
	Icon         string   `json:"icon"`
	Soul         string   `json:"soul"`
	GroupID      string   `json:"group_id"`
	Tools        []string `json:"tools"`
	Knowledge    []string `json:"knowledge"`
	MCP          []string `json:"mcp"`
	Skills       []string `json:"skills"`
}

func (b agentBody) input() store.AgentInput {
	return store.AgentInput{Name: b.Name, SystemPrompt: b.SystemPrompt, Model: b.Model,
		Color: sanitizeColor(b.Color), Icon: sanitizeIcon(b.Icon), Soul: b.Soul, GroupID: b.GroupID}
}

func (a *API) listAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := a.store.ListAgents(r.Context(), store.DefaultOrgID)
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
	id, err := a.store.CreateAgent(r.Context(), store.DefaultOrgID, b.input())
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
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, ag)
}

func (a *API) updateAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var b agentBody
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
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
	if err := a.store.DeleteAgent(r.Context(), r.PathValue("id")); err != nil {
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
	if err := a.store.SetAgentMCP(r.Context(), id, b.MCP); err != nil {
		return err
	}
	return a.store.SetAgentSkills(r.Context(), id, b.Skills)
}
