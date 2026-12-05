package runtimesvc

import (
	"context"
	"testing"

	"aapcp/internal/pb"
	"aapcp/internal/store"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// fakeBindStore: token "tok-a" is bound to session "sess-a" of agent "agent-a" (knowledge kb-a).
// It embeds Store (nil): a method not stubbed here panics if a refused request reaches it.
type fakeBindStore struct {
	Store
	listed, tasked []string // session ids that reached the data layer
}

func (f *fakeBindStore) WorkerTokenSession(_ context.Context, token string) (string, bool) {
	if token == "tok-a" {
		return "sess-a", true
	}
	return "", false
}
func (f *fakeBindStore) ValidWorkerToken(_ context.Context, token string) bool {
	return token == "tok-a"
}
func (f *fakeBindStore) AgentForWorkerToken(_ context.Context, token string) (string, string, error) {
	if token == "tok-a" {
		return "agent-a", "org-a", nil
	}
	return "", "", context.Canceled
}
func (f *fakeBindStore) WorkspaceForWorkerToken(context.Context, string) (string, bool) {
	return "", false
}
func (f *fakeBindStore) GetAgent(_ context.Context, id string) (*store.Agent, error) {
	return &store.Agent{ID: id, Name: id, Knowledge: []string{"kb-" + id[len(id)-1:]}}, nil
}
func (f *fakeBindStore) ListEvents(_ context.Context, sid string, _ int64) ([]*pb.Event, error) {
	f.listed = append(f.listed, sid)
	return []*pb.Event{{SessionId: sid, Seq: 1}}, nil
}
func (f *fakeBindStore) TaskForSession(_ context.Context, sid string) (string, string, error) {
	f.tasked = append(f.tasked, sid)
	return "task-" + sid, "", nil
}
func (f *fakeBindStore) RevokeWorkerToken(context.Context, string) error             { return nil }
func (f *fakeBindStore) SetTaskResult(context.Context, string, string, string) error { return nil }
func (f *fakeBindStore) ListFiles(context.Context, []string) ([]store.KFile, error) {
	return []store.KFile{{Path: "a.md"}}, nil
}
func (f *fakeBindStore) GetFile(context.Context, []string, string) (string, error) {
	return "secret notes", nil
}
func (f *fakeBindStore) SearchKnowledge(context.Context, []string, []float64, int) ([]store.KHit, error) {
	return []store.KHit{{Content: "secret notes"}}, nil
}

type fakeEmbedder struct{}

func (fakeEmbedder) Embed(string) ([]float64, error) { return []float64{1}, nil }

func denied(t *testing.T, what string, err error) {
	t.Helper()
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("%s: want PermissionDenied, got %v", what, err)
	}
}

// A worker token only reaches its own session's history and task.
func TestSessionBinding(t *testing.T) {
	st := &fakeBindStore{}
	s := &Server{store: st}
	tok := withToken("tok-a")

	_, err := s.GetHistory(tok, &pb.SessionRef{SessionId: "sess-b"})
	denied(t, "GetHistory of another session", err)
	_, err = s.UpdateTask(tok, &pb.UpdateTaskRequest{SessionId: "sess-b", Status: "completed"})
	denied(t, "UpdateTask of another session", err)
	if len(st.listed)+len(st.tasked) != 0 {
		t.Fatalf("refused requests reached the store: %v %v", st.listed, st.tasked)
	}

	// own session, named or left empty (the token decides) — this is the resume path
	for _, sid := range []string{"sess-a", ""} {
		h, err := s.GetHistory(tok, &pb.SessionRef{SessionId: sid})
		if err != nil || len(h.Events) != 1 || h.Events[0].SessionId != "sess-a" {
			t.Fatalf("GetHistory(%q) = %v, %v", sid, h, err)
		}
	}
	if r, err := s.UpdateTask(tok, &pb.UpdateTaskRequest{SessionId: "sess-a", Status: "completed"}); err != nil || !r.Ok {
		t.Fatalf("UpdateTask own session: %v, %v", r, err)
	}

	// insecure dev (no live token): the request's session id is used, so a keyless host worker still resumes
	for _, ctx := range []context.Context{context.Background(), withToken("forged")} {
		h, err := s.GetHistory(ctx, &pb.SessionRef{SessionId: "sess-dev"})
		if err != nil || h.Events[0].SessionId != "sess-dev" {
			t.Fatalf("keyless GetHistory = %v, %v", h, err)
		}
	}
	// ...and that path does not exist in secure mode: the interceptor rejects those calls first
	auth := NewAuth(st, true)
	for _, ctx := range []context.Context{context.Background(), withToken("forged")} {
		if err := auth.check(ctx, "/runtime.Runtime/GetHistory"); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("secure mode without a live token: want Unauthenticated, got %v", err)
		}
	}
	if err := auth.check(tok, "/runtime.Runtime/GetHistory"); err != nil {
		t.Fatal(err)
	}
}

// A worker token only reaches its own agent's config and knowledge bases.
func TestAgentAndKnowledgeBinding(t *testing.T) {
	s := &Server{store: &fakeBindStore{}, embedder: fakeEmbedder{}}
	tok := withToken("tok-a")

	_, err := s.GetAgent(tok, &pb.GetAgentRequest{AgentId: "agent-b"})
	denied(t, "GetAgent of another agent", err)
	_, err = s.UpsertKBFile(tok, &pb.KBWriteRequest{AgentId: "agent-b", Path: "x.md", Content: "x"})
	denied(t, "UpsertKBFile into another agent's KB", err)
	for _, kbs := range [][]string{{"kb-b"}, {"kb-a", "kb-b"}} { // one foreign id refuses the whole call
		_, err = s.ListKBFiles(tok, &pb.KBRef{KbIds: kbs})
		denied(t, "ListKBFiles", err)
		_, err = s.GetKBFile(tok, &pb.KBFileRequest{KbIds: kbs, Path: "a.md"})
		denied(t, "GetKBFile", err)
		_, err = s.SearchKnowledge(tok, &pb.SearchKnowledgeRequest{KbIds: kbs, Query: "q"})
		denied(t, "SearchKnowledge", err)
	}

	if cfg, err := s.GetAgent(tok, &pb.GetAgentRequest{AgentId: "agent-a"}); err != nil || cfg.Id != "agent-a" {
		t.Fatalf("GetAgent own agent: %v, %v", cfg, err)
	}
	own := []string{"kb-a"}
	if f, err := s.ListKBFiles(tok, &pb.KBRef{KbIds: own}); err != nil || len(f.Files) != 1 {
		t.Fatalf("ListKBFiles own KB: %v, %v", f, err)
	}
	if c, err := s.GetKBFile(tok, &pb.KBFileRequest{KbIds: own, Path: "a.md"}); err != nil || c.Content == "" {
		t.Fatalf("GetKBFile own KB: %v, %v", c, err)
	}
	if r, err := s.SearchKnowledge(tok, &pb.SearchKnowledgeRequest{KbIds: own, Query: "q"}); err != nil || len(r.Hits) != 1 {
		t.Fatalf("SearchKnowledge own KB: %v, %v", r, err)
	}
	// insecure dev (no token): unchanged
	if _, err := s.ListKBFiles(context.Background(), &pb.KBRef{KbIds: []string{"kb-b"}}); err != nil {
		t.Fatal(err)
	}
}
