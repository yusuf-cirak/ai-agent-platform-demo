package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"aapcp/internal/auth"
	"aapcp/internal/store"
)

// GET /workspaces — workspaces in the caller's tenant.
func (a *API) listWorkspaces(w http.ResponseWriter, r *http.Request) {
	ws, err := a.store.ListWorkspaces(r.Context(), auth.OrgID(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, ws)
}

// POST /workspaces {name} — create a workspace in the caller's tenant (tenant admin/owner).
func (a *API) createWorkspace(w http.ResponseWriter, r *http.Request) {
	if !auth.AtLeast(auth.Role(r.Context()), "admin") {
		http.Error(w, "admin required", http.StatusForbidden)
		return
	}
	var b struct{ Name string }
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	id, err := a.store.CreateWorkspace(r.Context(), auth.OrgID(r.Context()), b.Name, auth.UserID(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

// GET /workspaces/{id}/members — members of a workspace (must be a member to view).
func (a *API) listMembers(w http.ResponseWriter, r *http.Request) {
	wsID := r.PathValue("id")
	if _, ok := a.store.RoleForWorkspace(r.Context(), auth.UserID(r.Context()), wsID); !ok && auth.UserID(r.Context()) != "dev" {
		http.Error(w, "not a member", http.StatusForbidden)
		return
	}
	m, err := a.store.ListWorkspaceMembers(r.Context(), wsID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// POST /workspaces/{id}/members {email, role} — invite/re-role (workspace admin).
func (a *API) addMember(w http.ResponseWriter, r *http.Request) {
	wsID := r.PathValue("id")
	if !a.wsAdmin(r, wsID) {
		http.Error(w, "workspace admin required", http.StatusForbidden)
		return
	}
	var b struct{ Email, Role string }
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Email == "" {
		http.Error(w, "email required", http.StatusBadRequest)
		return
	}
	if b.Role == "" {
		b.Role = "member"
	}
	if b.Role != "viewer" && b.Role != "member" && b.Role != "admin" {
		http.Error(w, "role must be viewer|member|admin", http.StatusBadRequest)
		return
	}
	org, _ := a.store.WorkspaceOrg(r.Context(), wsID)
	if err := a.store.AddMember(r.Context(), org, wsID, b.Email, b.Role); err != nil {
		http.Error(w, "no such user (they must sign up first)", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DELETE /workspaces/{id}/members/{uid}
func (a *API) removeMember(w http.ResponseWriter, r *http.Request) {
	wsID := r.PathValue("id")
	if !a.wsAdmin(r, wsID) {
		http.Error(w, "workspace admin required", http.StatusForbidden)
		return
	}
	if err := a.store.RemoveMember(r.Context(), wsID, r.PathValue("uid")); err != nil {
		if errors.Is(err, store.ErrLastAdmin) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// wsAdmin reports whether the caller is admin+ of the given workspace (dev-bypass counts).
func (a *API) wsAdmin(r *http.Request, wsID string) bool {
	uid := auth.UserID(r.Context())
	if uid == "dev" {
		return true
	}
	role, ok := a.store.RoleForWorkspace(r.Context(), uid, wsID)
	return ok && auth.AtLeast(role, "admin")
}
