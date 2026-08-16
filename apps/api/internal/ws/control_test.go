package ws

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"aapcp/internal/auth"
	"aapcp/internal/pb"
	"aapcp/internal/runtimesvc"
)

type fakeStore struct{ ws string }

func (f fakeStore) ListEvents(context.Context, string, int64) ([]*pb.Event, error)   { return nil, nil }
func (f fakeStore) RecordIntervention(context.Context, string, string, string) error { return nil }
func (f fakeStore) SessionWorkspace(context.Context, string) (string, error)         { return f.ws, nil }

// intervene from the lock holder, on a valid session, authorizes and routes the command.
// (Router delivery isn't observable here — register() is unexported in runtimesvc — so we
// assert the endpoint's authorization + routing decision: 200 + the cmd echoed in the body.)
func TestControlIntervene(t *testing.T) {
	h := NewHub(fakeStore{ws: "wsA"}, nil, runtimesvc.NewCommandRouter())
	h.ctrl.acquire("s1", "userA") // caller already holds control

	body := `{"action":"intervene","cmd":"inject_message","payload":{"message":"hi"}}`
	req := httptest.NewRequest("POST", "/api/sessions/s1/control", strings.NewReader(body))
	req.SetPathValue("id", "s1")
	req = req.WithContext(auth.With(req.Context(), auth.Ctx{UserID: "userA", WorkspaceID: "wsA", Role: "admin"}))
	rec := httptest.NewRecorder()

	h.Control(rec, req)

	if rec.Code != 200 {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"cmd":"inject_message"`) {
		t.Fatalf("want cmd echoed in body, got %s", rec.Body.String())
	}
}

// viewers are read-only: control is refused regardless of the lock.
func TestControlViewerForbidden(t *testing.T) {
	h := NewHub(fakeStore{ws: "wsA"}, nil, runtimesvc.NewCommandRouter())

	body := `{"action":"intervene","cmd":"inject_message","payload":{}}`
	req := httptest.NewRequest("POST", "/api/sessions/s1/control", strings.NewReader(body))
	req.SetPathValue("id", "s1")
	req = req.WithContext(auth.With(req.Context(), auth.Ctx{UserID: "userA", WorkspaceID: "wsA", Role: "viewer"}))
	rec := httptest.NewRecorder()

	h.Control(rec, req)

	if rec.Code != 403 {
		t.Fatalf("want 403 for viewer, got %d: %s", rec.Code, rec.Body.String())
	}
}
