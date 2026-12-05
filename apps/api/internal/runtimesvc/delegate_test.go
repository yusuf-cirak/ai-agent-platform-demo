package runtimesvc

import (
	"context"
	"errors"
	"testing"
	"time"

	"aapcp/internal/pb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// fakeDelStore embeds Store (nil): any method not stubbed here panics if reached.
type fakeDelStore struct {
	Store
	polls int
}

func (f *fakeDelStore) WorkerTokenSession(_ context.Context, token string) (string, bool) {
	if token == "tok-parent" {
		return "parent-1", true
	}
	return "", false
}
func (f *fakeDelStore) SessionStatus(_ context.Context, _ string) (string, error) {
	f.polls++
	if f.polls < 2 {
		return "running", nil
	}
	return "completed", nil
}
func (f *fakeDelStore) SessionResult(_ context.Context, _ string) (string, error) {
	return "child answer", nil
}

type fakeDelegator struct {
	parent, task, key string
	err               error
}

func (f *fakeDelegator) Delegate(_ context.Context, parent, task, key string) (string, error) {
	f.parent, f.task, f.key = parent, task, key
	return "child-1", f.err
}

func withToken(tok string) context.Context {
	return metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-worker-token", tok))
}

func TestDelegate(t *testing.T) {
	delegatePoll = 5 * time.Millisecond
	d := &fakeDelegator{}
	s := &Server{store: &fakeDelStore{}, router: NewCommandRouter(), delegator: d}

	// no / unknown token -> refused before anything launches (parent is never client-supplied)
	for _, ctx := range []context.Context{context.Background(), withToken("forged")} {
		if _, err := s.Delegate(ctx, &pb.DelegateRequest{Task: "x"}); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("want Unauthenticated, got %v", err)
		}
	}
	if d.parent != "" {
		t.Fatal("delegator must not run without a session-bound token")
	}

	// valid token: parent comes from the token; blocks until the child is terminal
	resp, err := s.Delegate(withToken("tok-parent"), &pb.DelegateRequest{Task: " research X ", IdempotencyKey: "parent-1:7"})
	if err != nil {
		t.Fatal(err)
	}
	if d.parent != "parent-1" || d.task != "research X" || d.key != "parent-1:7" {
		t.Fatalf("delegator got parent=%q task=%q key=%q", d.parent, d.task, d.key)
	}
	if resp.SessionId != "child-1" || resp.Status != "completed" || resp.Result != "child answer" {
		t.Fatalf("unexpected response %+v", resp)
	}

	// a refusal (depth / budget / caps) surfaces as an error, not a hang
	d.err = errors.New("delegation refused")
	if _, err := s.Delegate(withToken("tok-parent"), &pb.DelegateRequest{Task: "x"}); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("want FailedPrecondition, got %v", err)
	}
}
