package api

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

	"aapcp/internal/auth"
)

var envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// envDeny are loader/interpreter-hijack env names a skill must not set.
var envDeny = map[string]bool{
	"PATH": true, "IFS": true, "ENV": true, "BASH_ENV": true, "SHELLOPTS": true, "BASHOPTS": true,
	"PS4": true, "PROMPT_COMMAND": true, "PYTHONSTARTUP": true, "PYTHONPATH": true, "PYTHONHOME": true,
	"NODE_OPTIONS": true, "PERL5OPT": true, "RUBYOPT": true, "GIT_SSH_COMMAND": true, "GCONV_PATH": true,
	"HOSTALIASES": true, "LOCALDOMAIN": true, "RES_OPTIONS": true, "NLSPATH": true, "TERMINFO": true,
	"TERMINFO_DIRS": true, "LD_PRELOAD": true, "LD_LIBRARY_PATH": true,
}

func safeEnvName(name string) bool {
	return envNameRe.MatchString(name) && !envDeny[name] &&
		!strings.HasPrefix(name, "LD_") && !strings.HasPrefix(name, "DYLD_")
}

func (a *API) listSkills(w http.ResponseWriter, r *http.Request) {
	sk, err := a.store.ListSkills(r.Context(), auth.Scope(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, sk)
}

func (a *API) createSkill(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name    string            `json:"name"`
		Prompt  string            `json:"prompt"`
		Scripts map[string]string `json:"scripts"`
		Env     map[string]string `json:"env"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	for k := range b.Env { // block loader/interpreter-hijack env names (defense in depth vs the worker)
		if !safeEnvName(k) {
			http.Error(w, "unsafe env var name: "+k, http.StatusBadRequest)
			return
		}
	}
	id, err := a.store.CreateSkill(r.Context(), auth.Scope(r.Context()), b.Name, b.Prompt, b.Scripts, b.Env, false)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (a *API) deleteSkill(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DeleteSkill(r.Context(), r.PathValue("id")); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
