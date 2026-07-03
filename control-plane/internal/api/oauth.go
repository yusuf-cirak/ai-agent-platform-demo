package api

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"sync"
	"time"

	"aapcp/internal/auth"
	"aapcp/internal/store"
)

// oauthStates holds pending CSRF states -> provider (single-instance; a table for multi-CP).
var (
	oauthMu     sync.Mutex
	oauthStates = map[string]oauthState{}
)

type oauthState struct {
	provider string
	at       time.Time
}

func newState(provider string) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	st := hex.EncodeToString(b)
	oauthMu.Lock()
	oauthStates[st] = oauthState{provider, time.Now()}
	// opportunistic GC of stale states
	for k, v := range oauthStates {
		if time.Since(v.at) > 10*time.Minute {
			delete(oauthStates, k)
		}
	}
	oauthMu.Unlock()
	return st
}

func takeState(st string) (string, bool) {
	oauthMu.Lock()
	defer oauthMu.Unlock()
	s, ok := oauthStates[st]
	if ok {
		delete(oauthStates, st)
	}
	return s.provider, ok && time.Since(s.at) < 10*time.Minute
}

type oauthProviderView struct {
	store.OAuthProvider
	Configured bool `json:"configured"`
	Connected  bool `json:"connected"`
}

// GET /oauth/providers — providers + whether they're configured + connected.
func (a *API) oauthProviders(w http.ResponseWriter, r *http.Request) {
	conns, _ := a.store.ListOAuthConnections(r.Context(), auth.Scope(r.Context()))
	connected := map[string]bool{}
	for _, c := range conns {
		connected[c.Provider] = true
	}
	out := []oauthProviderView{}
	for _, p := range store.OAuthProviders {
		url, err := store.AuthorizeURL(p.Key, "probe")
		out = append(out, oauthProviderView{OAuthProvider: p, Configured: err == nil && url != "", Connected: connected[p.Key]})
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /oauth/{provider}/connect — redirect the user to the provider's consent screen.
func (a *API) oauthConnect(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	url, err := store.AuthorizeURL(provider, newState(provider))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, url, http.StatusFound)
}

// GET /oauth/{provider}/callback — exchange the code for tokens, store them, back to the UI.
func (a *API) oauthCallback(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	code := r.URL.Query().Get("code")
	prov, ok := takeState(r.URL.Query().Get("state"))
	if !ok || prov != provider || code == "" {
		http.Error(w, "invalid oauth state or code", http.StatusBadRequest)
		return
	}
	if err := a.store.ExchangeAndStore(r.Context(), auth.Scope(r.Context()), provider, code); err != nil {
		http.Error(w, "oauth exchange failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	http.Redirect(w, r, "/integrations.html?connected="+provider, http.StatusFound)
}

// GET /oauth/connections — connected providers (no tokens).
func (a *API) oauthConnections(w http.ResponseWriter, r *http.Request) {
	c, err := a.store.ListOAuthConnections(r.Context(), auth.Scope(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// DELETE /oauth/{provider} — disconnect.
func (a *API) oauthDisconnect(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DeleteOAuthConnection(r.Context(), auth.Scope(r.Context()), r.PathValue("provider")); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
