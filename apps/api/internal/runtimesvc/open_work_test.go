package runtimesvc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"aapcp/internal/pb"
	"aapcp/internal/store"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fakeGradeStore struct{ Store }

func (fakeGradeStore) WorkerTokenSession(_ context.Context, token string) (string, bool) {
	switch token {
	case "tok-a":
		return "sess-a", true
	case "tok-b":
		return "sess-b", true
	}
	return "", false
}
func (fakeGradeStore) AgentForWorkerToken(context.Context, string) (string, string, error) {
	return "agent", "org-1", nil
}
func (fakeGradeStore) GetSettings(context.Context, string) (store.Settings, error) {
	return store.Settings{}, nil
}
func (fakeGradeStore) OrgSecretValue(context.Context, string, string) (string, bool) {
	return "", false
}

// GradeOutcome is a judge LLM call: only a session-bound worker may make it, and each session
// only a bounded number of times.
func TestGradeOutcomeIsSessionBoundAndCapped(t *testing.T) {
	judged := 0
	judge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		judged++
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"score\": 40, \"satisfied\": false, \"feedback\": \"more\"}"}}]}`))
	}))
	defer judge.Close()
	t.Setenv("LITELLM_URL", judge.URL)
	t.Setenv("GRADE_MAX_PER_SESSION", "2")
	s := &Server{store: fakeGradeStore{}, router: NewCommandRouter()}
	req := &pb.GradeRequest{Task: "t", Rubric: "r", Answer: "a"}

	// no token / a token bound to no session -> refused, the judge is never called
	for _, ctx := range []context.Context{context.Background(), withToken("forged")} {
		if _, err := s.GradeOutcome(ctx, req); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("want Unauthenticated, got %v", err)
		}
	}
	if judged != 0 {
		t.Fatal("judge called without a session-bound token")
	}
	for i := 0; i < 2; i++ {
		r, err := s.GradeOutcome(withToken("tok-a"), req)
		if err != nil || r.Score != 40 || r.Satisfied {
			t.Fatalf("call %d: %+v %v", i, r, err)
		}
	}
	if _, err := s.GradeOutcome(withToken("tok-a"), req); status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("third call: want ResourceExhausted, got %v", err)
	}
	if judged != 2 {
		t.Fatalf("judge called %d times, want 2", judged)
	}
	// the cap is per session, and an empty answer is answered without the judge or the budget
	if _, err := s.GradeOutcome(withToken("tok-b"), req); err != nil {
		t.Fatalf("another session must have its own budget: %v", err)
	}
	if r, err := s.GradeOutcome(withToken("tok-a"), &pb.GradeRequest{Rubric: "r"}); err != nil || !r.Satisfied {
		t.Fatalf("empty answer: %+v %v", r, err)
	}
	if got := clip("héllo", 2); got != "hé" {
		t.Fatalf("clip cuts runes, got %q", got)
	}
}

func TestSendWhenReady(t *testing.T) {
	r := NewCommandRouter()
	early := &pb.Command{Type: "inject_message", Payload: "early"}
	r.SendWhenReady("s1", early) // worker not connected yet -> held
	if r.Send("s1", &pb.Command{Type: "pause"}) {
		t.Fatal("Send must still report no live worker")
	}
	ch := r.register("s1")
	select {
	case got := <-ch:
		if got != early {
			t.Fatalf("got %+v", got)
		}
	default:
		t.Fatal("held command not delivered on connect")
	}
	r.SendWhenReady("s1", &pb.Command{Type: "x"}) // connected -> delivered at once, nothing held
	if got := <-ch; got.Type != "x" || len(r.pending) != 0 {
		t.Fatalf("got %+v pending=%d", got, len(r.pending))
	}
	// a worker that never connects: the held command is dropped after the TTL
	pendingTTL = 20 * time.Millisecond
	defer func() { pendingTTL = 10 * time.Minute }()
	r.SendWhenReady("never", &pb.Command{Type: "y"})
	time.Sleep(80 * time.Millisecond)
	r.mu.RLock()
	n := len(r.pending)
	r.mu.RUnlock()
	if n != 0 {
		t.Fatalf("%d held command(s) outlived the TTL", n)
	}
}
