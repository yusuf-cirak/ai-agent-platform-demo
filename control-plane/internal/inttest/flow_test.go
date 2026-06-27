package inttest

import (
	"context"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"aapcp/internal/pb"
	"aapcp/internal/runtimesvc"
	"aapcp/internal/store"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

func dsn() string {
	if v := os.Getenv("DATABASE_URL"); v != "" {
		return v
	}
	return "postgres://aap:aap@localhost:5432/aap?sslmode=disable"
}

// End-to-end Faz 2: gRPC event ingest -> Postgres event store, plus command fan-down.
func TestSessionIngestAndCommand(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()

	sessionID, err := st.CreateSession(ctx, "w1", "2+2", "")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	router := runtimesvc.NewCommandRouter()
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

	stream, err := pb.NewRuntimeClient(conn).Session(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// worker pushes events
	events := []*pb.Event{
		{SessionId: sessionID, WorkId: "w1", Seq: 1, Type: "TaskStarted", Payload: `{"task":"2+2"}`, Ts: 1.0},
		{SessionId: sessionID, WorkId: "w1", Seq: 2, Type: "PlanCreated", Payload: `{"steps":["a"]}`, Ts: 2.0},
		{SessionId: sessionID, WorkId: "w1", Seq: 3, Type: "TaskCompleted", Payload: `{"summary":"ok"}`, Ts: 3.0},
	}
	if err := stream.Send(events[0]); err != nil {
		t.Fatal(err)
	}

	// after the first event the worker is registered; control plane can push a command down
	gotCmd := make(chan *pb.Command, 1)
	go func() {
		c, e := stream.Recv()
		if e == nil {
			gotCmd <- c
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for !router.Send(sessionID, &pb.Command{Type: "pause", Payload: `{}`}) {
		if time.Now().After(deadline) {
			t.Fatal("worker never registered for commands")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case c := <-gotCmd:
		if c.Type != "pause" {
			t.Fatalf("got cmd %q", c.Type)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("command not received by worker")
	}

	for _, e := range events[1:] {
		if err := stream.Send(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	// drain until server closes
	for {
		if _, e := stream.Recv(); e == io.EOF || e != nil {
			break
		}
	}
	time.Sleep(100 * time.Millisecond) // let final appends commit

	stored, err := st.ListEvents(ctx, sessionID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 3 {
		t.Fatalf("want 3 events, got %d", len(stored))
	}
	if stored[0].Type != "TaskStarted" || stored[2].Type != "TaskCompleted" {
		t.Fatalf("bad order: %v", []string{stored[0].Type, stored[1].Type, stored[2].Type})
	}
	for i, e := range stored {
		if e.Seq != int64(i+1) {
			t.Fatalf("seq gap at %d: %d", i, e.Seq)
		}
	}
}
