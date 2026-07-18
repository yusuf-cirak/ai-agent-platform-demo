package api

import (
	"encoding/json"
	"net/http"
	"time"

	"aapcp/internal/auth"
)

func setSessionCookie(w http.ResponseWriter, r *http.Request, name, val string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: val, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil, MaxAge: maxAge,
	})
}

func (a *API) signup(w http.ResponseWriter, r *http.Request) {
	if !a.authRateOK(w, r) {
		return
	}
	var b struct{ Email, Password, Name string }
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	uid, err := a.store.Signup(r.Context(), b.Email, b.Password, b.Name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest) // e.g. duplicate email / weak password
		return
	}
	a.startSession(w, r, uid)
	writeJSON(w, http.StatusCreated, map[string]string{"id": uid})
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if !a.authRateOK(w, r) {
		return
	}
	var b struct{ Email, Password string }
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	uid, err := a.store.Login(r.Context(), b.Email, b.Password)
	if err != nil {
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
		return
	}
	a.startSession(w, r, uid)
	writeJSON(w, http.StatusOK, map[string]string{"id": uid})
}

// startSession mints a login session + sets the cookie, and defaults the active workspace.
func (a *API) startSession(w http.ResponseWriter, r *http.Request, uid string) {
	sid, _ := a.store.CreateAuthSession(r.Context(), uid)
	setSessionCookie(w, r, auth.CookieSession, sid, int(30*24*time.Hour/time.Second))
	if ms, _ := a.store.MembershipsForUser(r.Context(), uid); len(ms) > 0 {
		setSessionCookie(w, r, auth.CookieWS, ms[0].WorkspaceID, int(30*24*time.Hour/time.Second))
	}
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.CookieSession); err == nil {
		_ = a.store.DeleteAuthSession(r.Context(), c.Value)
	}
	setSessionCookie(w, r, auth.CookieSession, "", -1)
	setSessionCookie(w, r, auth.CookieWS, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

// GET /auth/me — the logged-in user, their memberships, and the active workspace/role.
func (a *API) me(w http.ResponseWriter, r *http.Request) {
	uid := auth.UserID(r.Context())
	if uid == "" || uid == "dev" { // dev-bypass principal has no user row
		writeJSON(w, http.StatusOK, map[string]any{
			"user": map[string]string{"id": uid, "email": "dev@local", "name": "Dev"},
			"memberships": []any{}, "active_workspace": auth.Scope(r.Context()), "role": auth.Role(r.Context()),
		})
		return
	}
	u, _ := a.store.GetUser(r.Context(), uid)
	ms, _ := a.store.MembershipsForUser(r.Context(), uid)
	writeJSON(w, http.StatusOK, map[string]any{
		"user": u, "memberships": ms,
		"active_workspace": auth.Scope(r.Context()), "role": auth.Role(r.Context()),
	})
}

// POST /auth/workspace {id} — switch the active workspace (must be a member).
func (a *API) switchWorkspace(w http.ResponseWriter, r *http.Request) {
	var b struct{ ID string }
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.ID == "" {
		http.Error(w, "id required", http.StatusBadRequest)
		return
	}
	uid := auth.UserID(r.Context())
	if _, ok := a.store.RoleForWorkspace(r.Context(), uid, b.ID); !ok {
		http.Error(w, "not a member of that workspace", http.StatusForbidden)
		return
	}
	setSessionCookie(w, r, auth.CookieWS, b.ID, int(30*24*time.Hour/time.Second))
	w.WriteHeader(http.StatusNoContent)
}
