package api

import (
	"encoding/json"
	"net/http"

	"aapcp/internal/auth"
)

func (a *API) createWork(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Goal string `json:"goal"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Goal == "" {
		http.Error(w, "goal required", http.StatusBadRequest)
		return
	}
	id, err := a.store.CreateLoop(r.Context(), auth.Scope(r.Context()), b.Goal)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (a *API) createTask(w http.ResponseWriter, r *http.Request) {
	workID := r.PathValue("id")
	var b struct {
		Title     string   `json:"title"`
		AgentID   string   `json:"agent_id"`
		DependsOn []string `json:"depends_on"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Title == "" {
		http.Error(w, "title required", http.StatusBadRequest)
		return
	}
	if !a.agentExists(r.Context(), b.AgentID) {
		http.Error(w, "unknown agent_id", http.StatusBadRequest)
		return
	}
	if len(b.DependsOn) > 0 { // every dependency must be a task in THIS work
		existing, err := a.store.LoopTaskIDs(r.Context(), workID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		set := idSet(existing, func(s string) string { return s })
		for _, dep := range b.DependsOn {
			if !set[dep] {
				http.Error(w, "depends_on references a task not in this work: "+dep, http.StatusBadRequest)
				return
			}
		}
	}
	id, err := a.store.CreateTask(r.Context(), workID, b.AgentID, b.Title, b.DependsOn)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (a *API) getWork(w http.ResponseWriter, r *http.Request) {
	work, err := a.store.GetLoop(r.Context(), r.PathValue("id"))
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, work)
}

func (a *API) workGraph(w http.ResponseWriter, r *http.Request) {
	g, err := a.store.LoopGraph(r.Context(), r.PathValue("id"))
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (a *API) forkWork(w http.ResponseWriter, r *http.Request) {
	id, err := a.store.ForkLoop(r.Context(), r.PathValue("id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (a *API) startWork(w http.ResponseWriter, r *http.Request) {
	if a.scheduler == nil {
		http.Error(w, "scheduler disabled (no k8s launcher)", http.StatusServiceUnavailable)
		return
	}
	if err := a.admitLoop(r.Context(), auth.Scope(r.Context())); err != nil {
		writeLaunchErr(w, err)
		return
	}
	if err := a.scheduler.StartLoop(r.Context(), r.PathValue("id")); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "started"})
}
