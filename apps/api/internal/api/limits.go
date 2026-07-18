package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"

	"aapcp/internal/auth"
)

// ErrLimit signals a concurrency cap was hit -> handlers map it to 429.
var ErrLimit = errors.New("concurrency limit reached")

// admitWorker enforces the per-org and system-wide concurrent-session caps (0 = unlimited).
func (a *API) admitWorker(ctx context.Context, orgID string) error {
	if s, _ := a.store.GetSettings(ctx, orgID); s.MaxWorkers > 0 {
		if n, _ := a.store.OrgActiveSessions(ctx, orgID); n >= s.MaxWorkers {
			return fmt.Errorf("%w: org worker limit (%d) reached", ErrLimit, s.MaxWorkers)
		}
	}
	if sys, _ := a.store.GetSystemLimits(ctx); sys.MaxWorkers > 0 {
		if n, _ := a.store.ActiveSessions(ctx); n >= sys.MaxWorkers {
			return fmt.Errorf("%w: system worker limit (%d) reached", ErrLimit, sys.MaxWorkers)
		}
	}
	return nil
}

// admitLoop enforces the per-org and system-wide concurrent-loop caps (0 = unlimited).
func (a *API) admitLoop(ctx context.Context, orgID string) error {
	if s, _ := a.store.GetSettings(ctx, orgID); s.MaxLoops > 0 {
		if n, _ := a.store.OrgActiveLoops(ctx, orgID); n >= s.MaxLoops {
			return fmt.Errorf("%w: org loop limit (%d) reached", ErrLimit, s.MaxLoops)
		}
	}
	if sys, _ := a.store.GetSystemLimits(ctx); sys.MaxLoops > 0 {
		if n, _ := a.store.ActiveLoops(ctx); n >= sys.MaxLoops {
			return fmt.Errorf("%w: system loop limit (%d) reached", ErrLimit, sys.MaxLoops)
		}
	}
	return nil
}

func (a *API) getSystemLimits(w http.ResponseWriter, r *http.Request) {
	l, err := a.store.GetSystemLimits(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (a *API) setSystemLimits(w http.ResponseWriter, r *http.Request) {
	// system_limits is a single platform-global row affecting EVERY tenant, and there is no
	// super-admin role — so a tenant owner shouldn't be able to change it via the API at all.
	// It's ops-managed: writable only when explicitly enabled (AAP_SYSTEM_LIMITS_WRITABLE=1),
	// and even then only by an owner. Default: 403 (set caps via config/env, not the API).
	if os.Getenv("AAP_SYSTEM_LIMITS_WRITABLE") != "1" {
		http.Error(w, "system limits are managed by ops (AAP_SYSTEM_LIMITS_WRITABLE not enabled)", http.StatusForbidden)
		return
	}
	if !auth.AtLeast(auth.Role(r.Context()), "owner") {
		http.Error(w, "owner required", http.StatusForbidden)
		return
	}
	var b struct {
		MaxWorkers int `json:"max_workers"`
		MaxLoops   int `json:"max_loops"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if b.MaxWorkers < 0 || b.MaxLoops < 0 {
		http.Error(w, "limits must be >= 0", http.StatusBadRequest)
		return
	}
	if err := a.store.SetSystemLimits(r.Context(), b.MaxWorkers, b.MaxLoops); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeLaunchErr maps a launch error to 429 (limit) or 500 (other).
func writeLaunchErr(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrLimit) {
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	}
	http.Error(w, err.Error(), http.StatusInternalServerError)
}