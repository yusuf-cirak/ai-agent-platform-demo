package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"aapcp/internal/auth"
	"aapcp/internal/provider"
)

func validProvider(name string) bool {
	for _, p := range provider.Catalog {
		if p.Name == name {
			return true
		}
	}
	return false
}

// looksLikeKey is a soft format guard (NOT the security boundary — the Test ping is).
func looksLikeKey(name, key string) bool {
	if strings.TrimSpace(key) == "" {
		return false
	}
	switch name {
	case "groq":
		return strings.HasPrefix(key, "gsk_")
	case "openrouter":
		return strings.HasPrefix(key, "sk-or-")
	}
	return true
}

func (a *API) listProviders(w http.ResponseWriter, r *http.Request) {
	org := auth.OrgID(r.Context()) // tenant-scoped BYOK keys
	out := []map[string]any{}
	for _, p := range provider.Catalog {
		configured, verified := a.store.OrgSecretStatus(r.Context(), org, "byok:"+p.Name)
		out = append(out, map[string]any{
			"name": p.Name, "label": p.Label, "signup_url": p.SignupURL,
			"configured": configured, "verified": verified,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) saveProvider(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validProvider(name) { // catalog is public (GET /providers); validate shape before authz
		http.Error(w, "unknown provider", http.StatusBadRequest)
		return
	}
	if !auth.AtLeast(auth.Role(r.Context()), "admin") { // workspace-wide BYOK key: admin-only (like budget/governance)
		http.Error(w, "admin required", http.StatusForbidden)
		return
	}
	var b struct {
		Key string `json:"key"`
	}
	_ = json.NewDecoder(r.Body).Decode(&b)
	if !looksLikeKey(name, b.Key) {
		http.Error(w, "key looks invalid for this provider", http.StatusBadRequest)
		return
	}
	org := auth.OrgID(r.Context())
	if _, err := a.store.CreateOrgSecret(r.Context(), org, "byok:"+name, "byok", b.Key); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// Validate the freshly-saved key with a live ping and persist the result, so the UI shows a
	// verified state on load (not just a "key exists" flag). Best-effort: a failed ping still
	// saves the key (leaves it unverified) — the user sees "unverified" and can retry Test.
	modelID := pingModel(name)
	ok, detail := pingLiteLLM(r.Context(), modelID, b.Key)
	_ = a.store.SetOrgSecretVerified(r.Context(), org, "byok:"+name, ok)
	writeJSON(w, http.StatusOK, map[string]any{"configured": true, "verified": ok, "detail": detail})
}

func (a *API) deleteProvider(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validProvider(name) {
		http.Error(w, "unknown provider", http.StatusBadRequest)
		return
	}
	if !auth.AtLeast(auth.Role(r.Context()), "admin") {
		http.Error(w, "admin required", http.StatusForbidden)
		return
	}
	if err := a.store.DeleteOrgSecretByName(r.Context(), auth.OrgID(r.Context()), "byok:"+name); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"configured": false})
}

func (a *API) testProvider(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validProvider(name) {
		http.Error(w, "unknown provider", http.StatusBadRequest)
		return
	}
	var b struct {
		Key string `json:"key"`
	}
	_ = json.NewDecoder(r.Body).Decode(&b)
	// Card-level Test sends no key: validate the SAVED BYOK key. In-dialog Test supplies a typed
	// key which overrides the stored one. Both read/write the tenant (org) scope — the save + list
	// paths store byok keys org-scoped (workspace_id NULL), so Test must use OrgID too, not the
	// workspace Scope (that mismatch made the card Test never find a saved key).
	org := auth.OrgID(r.Context())
	key := b.Key
	testingStored := key == ""
	if testingStored {
		if v, ok := a.store.OrgSecretValue(r.Context(), org, "byok:"+name); ok {
			key = v
		}
	}
	if key == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "detail": "no key configured"})
		return
	}
	ok, detail := pingLiteLLM(r.Context(), pingModel(name), key)
	// Persist only when validating the STORED key (a typed dialog key may differ from it; the
	// save flow stamps that one on save).
	if testingStored {
		_ = a.store.SetOrgSecretVerified(r.Context(), org, "byok:"+name, ok)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "detail": detail})
}

// pingModel returns the cheap known model id used to validate a provider's key.
func pingModel(name string) string {
	for _, p := range provider.Catalog {
		if p.Name == name {
			return p.Ping
		}
	}
	return ""
}

// pingLiteLLM sends a 1-token chat completion through LiteLLM to verify a BYOK key actually
// works (the format guard in looksLikeKey is not enough — this is the real check).
func pingLiteLLM(ctx context.Context, model, apiKey string) (bool, string) {
	url := os.Getenv("LITELLM_URL")
	if url == "" {
		return false, "LITELLM_URL not configured"
	}
	body, _ := json.Marshal(map[string]any{
		"model":      model,
		"api_key":    apiKey,
		"messages":   []map[string]string{{"role": "user", "content": "hi"}},
		"max_tokens": 1,
	})
	hreq, err := http.NewRequestWithContext(ctx, "POST", url+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return false, err.Error()
	}
	hreq.Header.Set("Content-Type", "application/json")
	litellmKey := os.Getenv("LITELLM_API_KEY")
	if litellmKey == "" {
		litellmKey = "sk-noauth"
	}
	hreq.Header.Set("Authorization", "Bearer "+litellmKey)
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(hreq)
	if err != nil {
		return false, err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return true, ""
	}
	b, _ := io.ReadAll(resp.Body)
	detail := strings.TrimSpace(string(b))
	if len(detail) > 300 {
		detail = detail[:300]
	}
	if detail == "" {
		detail = resp.Status
	}
	return false, detail
}
