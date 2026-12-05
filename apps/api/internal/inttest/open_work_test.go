package inttest

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"aapcp/internal/api"
	"aapcp/internal/auth"
	"aapcp/internal/pb"
	"aapcp/internal/runtimesvc"
	"aapcp/internal/store"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

// A parent that crashed and resumed repeats its delegate call with the same idempotency key:
// it must get the child it already started — one child row, no second launch.
func TestDelegateIsIdempotentPerKey(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()

	parent, err := st.CreateSession(ctx, "w-delegate-idem", "parent", "")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SetStatus(ctx, parent, "running")
	a := api.New(st) // no launcher / pool: the child row is created, nothing is started

	first, err := a.Delegate(ctx, parent, "research X", parent+":7")
	if err != nil {
		t.Fatal(err)
	}
	// the crashed parent is "running" again after its resume and re-runs request 7
	again, err := a.Delegate(ctx, parent, "research X", parent+":7")
	if err != nil || again != first {
		t.Fatalf("same key: got (%q, %v), want the first child %q", again, err, first)
	}
	// store level: the unique index refuses a second row even if two calls race past the lookup
	if _, err := st.CreateChildSession(ctx, parent, "research X", parent+":7", 2, 8); !errors.Is(err, store.ErrDelegateRefused) {
		t.Fatalf("duplicate key insert: want refusal, got %v", err)
	}
	// the idempotent answer needs no free child slot (the fan-out limit is already used up)
	t.Setenv("DELEGATE_MAX_CHILDREN", "1")
	if again, err := a.Delegate(ctx, parent, "research X", parent+":7"); err != nil || again != first {
		t.Fatalf("same key at the fan-out limit: got (%q, %v)", again, err)
	}
	t.Setenv("DELEGATE_MAX_CHILDREN", "8")
	// a different call (new request id) is a new child; calls without a key never dedupe
	other, err := a.Delegate(ctx, parent, "research X", parent+":8")
	if err != nil || other == first {
		t.Fatalf("new key: got (%q, %v), want a second child", other, err)
	}
	k1, _ := a.Delegate(ctx, parent, "no key", "")
	k2, _ := a.Delegate(ctx, parent, "no key", "")
	if k1 == "" || k1 == k2 {
		t.Fatalf("keyless calls must not dedupe: %q %q", k1, k2)
	}
	for _, id := range []string{first, other, k1, k2, parent} {
		_ = st.SetStatus(ctx, id, "failed")
	}
}

// Hidden per-chat agents are removed once nothing needs them, and never while a session that
// can still run or resume points at them.
func TestDeleteStaleChatAgents(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()

	newChat := func() string {
		id, err := st.CreateChatAgent(ctx, store.DefaultWorkspaceID, "")
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	orphan, done, suspended, running := newChat(), newChat(), newChat(), newChat()
	user, err := st.CreateAgent(ctx, store.DefaultWorkspaceID, store.AgentInput{Name: "chat-cleanup-user-agent"})
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteAgent(ctx, user)
	for agent, status := range map[string]string{done: "completed", suspended: "suspended", running: "running"} {
		sid, err := st.CreateSession(ctx, "w-chat-cleanup", "hi", agent)
		if err != nil {
			t.Fatal(err)
		}
		_ = st.SetStatus(ctx, sid, status)
		if status != "completed" {
			defer st.SetStatus(ctx, sid, "failed")
		}
	}
	exists := func(id string) bool { a, err := st.GetAgent(ctx, id); return err == nil && a != nil }

	// inside the TTL nothing of ours goes
	if _, err := st.DeleteStaleChatAgents(ctx, time.Hour); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{orphan, done, suspended, running, user} {
		if !exists(id) {
			t.Fatalf("agent %s deleted inside the TTL", id)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := st.DeleteStaleChatAgents(ctx, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if exists(orphan) || exists(done) {
		t.Fatal("stale chat agents (no session / only an ended session) must be deleted")
	}
	if !exists(suspended) || !exists(running) {
		t.Fatal("a chat agent with a resumable or running session must be kept")
	}
	if !exists(user) {
		t.Fatal("a user agent must never be deleted by the chat cleanup")
	}
	_ = st.DeleteAgent(ctx, suspended)
	_ = st.DeleteAgent(ctx, running)
}

// The vault (Secrets API) neither lists nor deletes names in the reserved "byok:" namespace.
func TestSecretsVaultHidesByok(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()
	if _, err := st.CreateSecret(ctx, store.DefaultWorkspaceID, "zz-vault-test", "generic", "v"); err != nil {
		t.Skipf("secrets need SECRETS_KEY: %v", err)
	}
	defer st.DeleteSecretByName(ctx, store.DefaultWorkspaceID, "zz-vault-test")
	// a workspace-scoped leftover of the old per-workspace BYOK flow
	legacy, err := st.CreateSecret(ctx, store.DefaultWorkspaceID, "byok:zz-legacy-test", "byok", "sk-legacy")
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteSecretByName(ctx, store.DefaultWorkspaceID, "byok:zz-legacy-test")
	// a tenant provider key, as the Providers API stores it
	if _, err := st.CreateOrgSecret(ctx, store.DefaultOrgID, "byok:zz-org-test", "byok", "sk-org"); err != nil {
		t.Fatal(err)
	}
	defer st.DeleteOrgSecretByName(ctx, store.DefaultOrgID, "byok:zz-org-test")

	list, err := st.ListSecrets(ctx, store.DefaultWorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, s := range list {
		if strings.HasPrefix(s.Name, "byok:") {
			t.Fatalf("vault lists a provider key: %s", s.Name)
		}
		seen = seen || s.Name == "zz-vault-test"
	}
	if !seen {
		t.Fatal("vault must still list ordinary secrets")
	}
	if ok, _ := st.DeleteSecret(ctx, legacy, store.DefaultWorkspaceID); ok {
		t.Fatal("vault delete must not remove a byok: secret")
	}
	if v, ok := st.OrgSecretValue(ctx, store.DefaultOrgID, "byok:zz-org-test"); !ok || v != "sk-org" {
		t.Fatal("provider key must be untouched")
	}
}

func TestWorkspaceSessionState(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()
	sid, err := st.CreateSession(ctx, "w-ws-state", "t", "")
	if err != nil {
		t.Fatal(err)
	}
	prefix := strings.ReplaceAll(sid, "-", "")[:12] // what k8s.jobName keeps of the id
	_ = st.AppendEvent(ctx, &pb.Event{SessionId: sid, Seq: 1, Type: "TaskSuspended", Payload: "{}", Ts: float64(time.Now().Unix())})
	_ = st.SetStatus(ctx, sid, "suspended")
	found, status, last, err := st.WorkspaceSessionState(ctx, prefix)
	if err != nil || !found || status != "suspended" || time.Since(last) > time.Minute || time.Since(last) < -time.Minute {
		t.Fatalf("got (%v, %q, %v, %v)", found, status, last, err)
	}
	_ = st.SetStatus(ctx, sid, "failed")
	if found, _, _, err := st.WorkspaceSessionState(ctx, "zzzzzzzzzzzz"); err != nil || found {
		t.Fatalf("unknown prefix: (%v, %v)", found, err)
	}
	if _, _, _, err := st.WorkspaceSessionState(ctx, ""); err == nil {
		t.Skip("fewer than two sessions in this database") // "" matches every session -> ambiguous
	}
}

// Files attached to the first chat message: POST /sessions validates them, tells the worker
// to wait (await_attachments) and hands them over as soon as the worker connects.
func TestFirstMessageAttachments(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()

	router := runtimesvc.NewCommandRouter()
	pool := &capturePool{}
	mux := api.New(st).WithCommands(router).WithPool(pool).Routes()
	post := func(body map[string]any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "/api/sessions", bytes.NewReader(b))
		r = r.WithContext(auth.With(r.Context(), auth.Ctx{UserID: store.DefaultUserID, OrgID: store.DefaultOrgID, WorkspaceID: store.DefaultWorkspaceID, Role: "owner"}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	png := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000"))

	// rejected before a session exists
	bad := post(map[string]any{"task": "look", "chat": true, "attachments": []map[string]string{{"name": "x.exe", "mime": "application/x-msdownload", "data": png}}})
	if bad.Code != http.StatusBadRequest || pool.got != nil {
		t.Fatalf("bad attachment: code %d, launched=%v", bad.Code, pool.got != nil)
	}

	ok := post(map[string]any{"task": "what is in this image?", "chat": true, "attachments": []map[string]string{{"name": "shot.png", "mime": "image/png", "data": png}}})
	if ok.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", ok.Code, ok.Body.String())
	}
	var created struct {
		SessionID string `json:"session_id"`
	}
	_ = json.Unmarshal(ok.Body.Bytes(), &created)
	defer st.SetStatus(ctx, created.SessionID, "failed")
	if pool.got == nil || !pool.got.AwaitAttachments || pool.got.SessionId != created.SessionID {
		t.Fatalf("assignment must tell the worker to wait for the files: %+v", pool.got)
	}
	plain := post(map[string]any{"task": "no files", "chat": true})
	var plainID struct {
		SessionID string `json:"session_id"`
	}
	_ = json.Unmarshal(plain.Body.Bytes(), &plainID)
	defer st.SetStatus(ctx, plainID.SessionID, "failed")
	if plain.Code != http.StatusCreated || pool.got.AwaitAttachments {
		t.Fatalf("a message without files must not wait: %d %+v", plain.Code, pool.got)
	}

	// the worker connects AFTER the POST returned: the held command is its first one
	lis := bufconn.Listen(1 << 20)
	gs := grpc.NewServer()
	pb.RegisterRuntimeServer(gs, runtimesvc.NewServer(st, router, nil, nil, nil))
	go gs.Serve(lis)
	defer gs.Stop()
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(_ context.Context, _ string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	stream, err := pb.NewRuntimeClient(conn).Session(sctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&pb.Event{SessionId: created.SessionID, Seq: 1, Type: "TaskStarted", Payload: "{}", Ts: 1}); err != nil {
		t.Fatal(err)
	}
	cmd, err := stream.Recv()
	if err != nil {
		t.Fatalf("worker never got the first message's files: %v", err)
	}
	var p struct {
		Attachments []struct{ Name, Mime, Data string }
	}
	if cmd.Type != "inject_message" || json.Unmarshal([]byte(cmd.Payload), &p) != nil ||
		len(p.Attachments) != 1 || p.Attachments[0].Name != "shot.png" || p.Attachments[0].Data != png {
		t.Fatalf("unexpected command %s %.200s", cmd.Type, cmd.Payload)
	}
}

type capturePool struct{ got *pb.Assignment }

func (p *capturePool) Assign(a *pb.Assignment) bool { p.got = a; return true }
