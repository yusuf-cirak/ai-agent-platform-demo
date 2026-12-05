package runtimesvc

import (
	"context"
	"testing"
	"time"
)

type fakeReaper struct{ calls chan string }

func (f *fakeReaper) ReapWorkspace(_ context.Context, _ string) error { f.calls <- "workspace"; return nil }
func (f *fakeReaper) ReapWorker(_ context.Context, _ string) error    { f.calls <- "worker"; return nil }

func next(t *testing.T, f *fakeReaper) string {
	t.Helper()
	select {
	case c := <-f.calls:
		return c
	case <-time.After(2 * time.Second):
		t.Fatal("reaper not called")
		return ""
	}
}

// A suspended session must keep its workspace (it resumes); only a terminal one drops it.
func TestReapKeepsWorkspaceOnSuspend(t *testing.T) {
	f := &fakeReaper{calls: make(chan string, 4)}
	s := &Server{reaper: f}

	s.reap("s1", false)
	if got := next(t, f); got != "worker" {
		t.Fatalf("suspend: want only worker reap, got %q first", got)
	}
	s.reap("s1", true)
	if a, b := next(t, f), next(t, f); a != "workspace" || b != "worker" {
		t.Fatalf("terminal: want workspace then worker, got %q %q", a, b)
	}
}
