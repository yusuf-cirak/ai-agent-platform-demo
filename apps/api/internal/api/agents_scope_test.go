package api

import (
	"context"
	"net/http/httptest"
	"testing"

	"aapcp/internal/auth"
	"aapcp/internal/store"
)

// fakeAgentStore embeds the Store interface (nil) so unrelated methods panic loudly if
// a test path accidentally reaches them; only GetAgent is stubbed for these IDOR checks.
type fakeAgentStore struct {
	Store
	ag  *store.Agent
	err error
}

func (f *fakeAgentStore) GetAgent(ctx context.Context, id string) (*store.Agent, error) {
	return f.ag, f.err
}

// TestGetAgentCrossWorkspace404 is the IDOR regression check: an agent that exists but
// belongs to another workspace must 404, not leak its data, to a caller in a different scope.
func TestGetAgentCrossWorkspace404(t *testing.T) {
	a := &API{store: &fakeAgentStore{ag: &store.Agent{ID: "a1", WorkspaceID: "ws-victim"}}}
	req := httptest.NewRequest("GET", "/agents/a1", nil)
	req.SetPathValue("id", "a1")
	req = req.WithContext(auth.With(req.Context(), auth.Ctx{UserID: "u1", OrgID: "org1", WorkspaceID: "ws-attacker", Role: "owner"}))
	rec := httptest.NewRecorder()
	a.getAgent(rec, req)
	if rec.Code != 404 {
		t.Fatalf("want 404 for cross-workspace agent GET, got %d", rec.Code)
	}
}

// TestGetAgentSameWorkspaceOK is the control: legitimate same-tenant access must still work.
func TestGetAgentSameWorkspaceOK(t *testing.T) {
	a := &API{store: &fakeAgentStore{ag: &store.Agent{ID: "a1", WorkspaceID: "ws-owner"}}}
	req := httptest.NewRequest("GET", "/agents/a1", nil)
	req.SetPathValue("id", "a1")
	req = req.WithContext(auth.With(req.Context(), auth.Ctx{UserID: "u1", OrgID: "org1", WorkspaceID: "ws-owner", Role: "owner"}))
	rec := httptest.NewRecorder()
	a.getAgent(rec, req)
	if rec.Code != 200 {
		t.Fatalf("want 200 for same-workspace agent GET, got %d", rec.Code)
	}
}

// TestDeleteAgentCrossWorkspace404 covers the delete path specifically (separate ownership
// check ahead of the store mutation).
func TestDeleteAgentCrossWorkspace404(t *testing.T) {
	a := &API{store: &fakeAgentStore{ag: &store.Agent{ID: "a1", WorkspaceID: "ws-victim"}}}
	req := httptest.NewRequest("DELETE", "/agents/a1", nil)
	req.SetPathValue("id", "a1")
	req = req.WithContext(auth.With(req.Context(), auth.Ctx{UserID: "u1", OrgID: "org1", WorkspaceID: "ws-attacker", Role: "owner"}))
	rec := httptest.NewRecorder()
	a.deleteAgent(rec, req)
	if rec.Code != 404 {
		t.Fatalf("want 404 for cross-workspace agent DELETE, got %d", rec.Code)
	}
}
