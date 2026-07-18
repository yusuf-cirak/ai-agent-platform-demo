package inttest

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"aapcp/internal/api"
	"aapcp/internal/auth"
	"aapcp/internal/bus"
	"aapcp/internal/pb"
	"aapcp/internal/runtimesvc"
	"aapcp/internal/store"
	"aapcp/internal/ws"

	"github.com/gorilla/websocket"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

func redisAddr() string {
	if v := os.Getenv("REDIS_ADDR"); v != "" {
		return v
	}
	return "localhost:6379"
}

func readFrame(t *testing.T, c *websocket.Conn) map[string]any {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, data, err := c.ReadMessage()
	if err != nil {
		t.Fatalf("ws read: %v", err)
	}
	var m map[string]any
	json.Unmarshal(data, &m)
	return m
}

// Faz 4: live multi-viewer fan-out, late-join backfill, controller-lock.
func TestLiveViewersAndLock(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()
	broker := bus.NewBroker(redisAddr())
	defer broker.Close()

	sessionID, err := st.CreateSession(ctx, "w1", "live", "")
	if err != nil {
		t.Fatal(err)
	}

	router := runtimesvc.NewCommandRouter()

	// gRPC (worker side) on bufconn
	lis := bufconn.Listen(1 << 20)
	gs := grpc.NewServer()
	pb.RegisterRuntimeServer(gs, runtimesvc.NewServer(st, router, broker, nil, nil))
	go gs.Serve(lis)
	defer gs.Stop()

	// HTTP + WS hub
	mux := api.New(st).Routes()
	hub := ws.NewHub(st, broker, router)
	// hub.Watch checks the session's workspace against auth.Scope(ctx) (IDOR guard); the
	// production router wires this route behind auth.Require, so inject the same dev
	// principal that CreateSession's agentless session defaults to.
	mux.HandleFunc("GET /sessions/{id}/watch", func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.With(r.Context(), auth.Ctx{UserID: "dev", OrgID: store.DefaultOrgID, WorkspaceID: store.DefaultWorkspaceID, Role: "owner"})
		hub.Watch(w, r.WithContext(ctx))
	})
	httpSrv := httptest.NewServer(mux)
	defer httpSrv.Close()
	wsURL := strings.Replace(httpSrv.URL, "http", "ws", 1) + "/sessions/" + sessionID + "/watch?last_seq=0"

	// viewer A connects BEFORE any events -> should see them live
	dialer := websocket.DefaultDialer
	cA, _, err := dialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cA.Close()
	if m := readFrame(t, cA); m["type"] != "control" {
		t.Fatalf("expected control hello, got %v", m)
	}

	// worker streams 3 events
	conn, _ := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(_ context.Context, _ string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	defer conn.Close()
	stream, _ := pb.NewRuntimeClient(conn).Session(ctx)
	for i := int64(1); i <= 3; i++ {
		typ := map[int64]string{1: "TaskStarted", 2: "StepCompleted", 3: "TaskCompleted"}[i]
		if err := stream.Send(&pb.Event{SessionId: sessionID, WorkId: "w1", Seq: i, Type: typ, Payload: "{}", Ts: float64(i)}); err != nil {
			t.Fatal(err)
		}
	}

	// viewer A receives all 3 live, in order
	for i := int64(1); i <= 3; i++ {
		m := readFrame(t, cA)
		if int64(m["seq"].(float64)) != i {
			t.Fatalf("viewer A frame %d: got seq %v", i, m["seq"])
		}
	}

	// late joiner C (after events committed) -> backfill from Postgres
	time.Sleep(150 * time.Millisecond)
	cC, _, err := dialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cC.Close()
	readFrame(t, cC) // control hello
	for i := int64(1); i <= 3; i++ {
		m := readFrame(t, cC)
		if int64(m["seq"].(float64)) != i {
			t.Fatalf("late-join backfill frame %d: got seq %v", i, m["seq"])
		}
	}

	// controller-lock: A acquires, C is denied
	cA.WriteJSON(map[string]any{"action": "acquire"})
	if m := readFrame(t, cA); m["ok"] != true || m["role"] != "controller" {
		t.Fatalf("A acquire: %v", m)
	}
	cC.WriteJSON(map[string]any{"action": "acquire"})
	if m := readFrame(t, cC); m["ok"] != false {
		t.Fatalf("C acquire should be denied: %v", m)
	}
	// non-controller intervene is rejected
	cC.WriteJSON(map[string]any{"action": "intervene", "cmd": "pause"})
	if m := readFrame(t, cC); m["ok"] != false || m["error"] != "not controller" {
		t.Fatalf("C intervene should be rejected: %v", m)
	}

	_ = http.StatusOK
}
