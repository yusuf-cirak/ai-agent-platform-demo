package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aapcp/internal/k8s"
	"aapcp/internal/provider"
	"aapcp/internal/store"
)

// fakeResumeStore embeds Store (nil): any method not stubbed here panics if reached.
type fakeResumeStore struct{ Store }

func (fakeResumeStore) GetSessionMeta(context.Context, string) (string, string, string, string, error) {
	return "w1", "agent-1", "the task", "suspended", nil
}
func (fakeResumeStore) SessionOrg(context.Context, string) (string, error) { return "org-1", nil }
func (fakeResumeStore) GetAgent(context.Context, string) (*store.Agent, error) {
	return &store.Agent{ID: "agent-1", Model: "cerebras/llama-3.3-70b"}, nil
}
func (fakeResumeStore) GetSettings(context.Context, string) (store.Settings, error) {
	return store.Settings{GateAll: true}, nil
}
func (fakeResumeStore) GetSystemLimits(context.Context) (store.SystemLimits, error) {
	return store.SystemLimits{}, nil
}
func (fakeResumeStore) IssueWorkerToken(context.Context, string, string, string) (string, error) {
	return "tok", nil
}
func (fakeResumeStore) SetStatus(context.Context, string, string) error { return nil }

type captureLauncher struct{ specs []k8s.LaunchSpec }

func (c *captureLauncher) LaunchWorker(_ context.Context, s k8s.LaunchSpec) (string, error) {
	c.specs = append(c.specs, s)
	return "job", nil
}
func (c *captureLauncher) ReapWorker(context.Context, string) error { return nil }

// A resumed session must carry the same model credential as its first launch.
func TestLaunchResumeCarriesModelCred(t *testing.T) {
	l := &captureLauncher{}
	a := New(fakeResumeStore{}).WithLauncher(l)
	a.secretGet = func(_ context.Context, org, name string) (string, bool) {
		return "csk-tenant", org == "org-1" && name == "byok:cerebras"
	}
	if _, err := a.launchResume(context.Background(), "sess-1"); err != nil {
		t.Fatal(err)
	}
	if len(l.specs) != 1 {
		t.Fatalf("launched %d workers", len(l.specs))
	}
	var cred provider.ModelCredential
	if err := json.Unmarshal([]byte(l.specs[0].SecretEnv["MODEL_CRED"]), &cred); err != nil {
		t.Fatalf("MODEL_CRED missing from the resume launch: %v", err)
	}
	if cred.Model != "cerebras/llama-3.3-70b" || cred.APIKey != "csk-tenant" {
		t.Fatalf("wrong credential: model=%q keySet=%v", cred.Model, cred.APIKey != "")
	}
	if !l.specs[0].Gate || l.specs[0].Token != "tok" {
		t.Fatal("resume must keep the approval gate and the worker token")
	}

	// the tenant removed its key while the session was suspended: fail closed, launch nothing
	a.secretGet = func(context.Context, string, string) (string, bool) { return "", false }
	if _, err := a.launchResume(context.Background(), "sess-1"); !errors.Is(err, provider.ErrMissingKey) {
		t.Fatalf("want ErrMissingKey, got %v", err)
	}
	if len(l.specs) != 1 {
		t.Fatal("a session without its key must not be relaunched")
	}
}

// "byok:" is the provider-key namespace: the vault API refuses it before touching the store
// (the embedded nil Store would panic).
func TestCreateSecretRefusesByokNames(t *testing.T) {
	a := New(fakeResumeStore{})
	for _, name := range []string{"byok:openai", "BYOK:groq", " byok:x"} {
		w := httptest.NewRecorder()
		a.createSecret(w, httptest.NewRequest("POST", "/api/secrets", strings.NewReader(`{"name":"`+name+`","value":"sk-1"}`)))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "reserved") {
			t.Fatalf("%q: got %d %s", name, w.Code, w.Body.String())
		}
	}
}

// The idempotent path answers from the stored child and touches nothing else (nil Store panics).
type fakeDelegateStore struct{ Store }

func (fakeDelegateStore) ChildByDelegateKey(_ context.Context, parent, key string) (string, bool) {
	return "child-1", parent == "p1" && key == "p1:7"
}

func TestDelegateSameKeyReturnsExistingChild(t *testing.T) {
	l := &captureLauncher{}
	a := New(fakeDelegateStore{}).WithLauncher(l)
	id, err := a.Delegate(context.Background(), "p1", "task", "p1:7")
	if err != nil || id != "child-1" || len(l.specs) != 0 {
		t.Fatalf("got (%q, %v), launches=%d", id, err, len(l.specs))
	}
}
