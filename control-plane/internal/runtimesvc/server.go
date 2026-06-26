package runtimesvc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"

	"aapcp/internal/pb"
)

// EventSink is the live fan-out hook (Redis Streams + WS hub in Faz 4). nil = no fan-out.
type EventSink interface {
	Publish(*pb.Event)
}

// Store is the durable event-sourcing backend the service needs.
type Store interface {
	AppendEvent(ctx context.Context, e *pb.Event) error
	SetStatus(ctx context.Context, sessionID, status string) error
	StoreMemory(ctx context.Context, sessionID, content string, embedding []float64) error
}

// Reaper deletes a finished worker's pod. Called ONLY after the terminal event
// (and thus all data, incl. StoreMemory) is durably persisted. nil = no reaping
// (host-only mode: the manually-started worker just exits).
type Reaper interface {
	ReapWorker(ctx context.Context, sessionID string) error
}

type Server struct {
	pb.UnimplementedRuntimeServer
	store  Store
	router *CommandRouter
	sink   EventSink
	reaper Reaper
}

func NewServer(store Store, router *CommandRouter, sink EventSink, reaper Reaper) *Server {
	return &Server{store: store, router: router, sink: sink, reaper: reaper}
}

// Session is the bidi stream: Events up (persisted + fanned out), Commands down.
func (s *Server) Session(stream pb.Runtime_SessionServer) error {
	ctx := stream.Context()
	ready := make(chan string, 1) // carries sessionID once the first event lands
	recvErr := make(chan error, 1)

	go func() { recvErr <- s.recvLoop(ctx, stream, ready) }()

	var cmdCh chan *pb.Command
	var sessionID string
	for {
		select {
		case <-ctx.Done():
			if sessionID != "" {
				s.router.unregister(sessionID)
			}
			return ctx.Err()
		case err := <-recvErr:
			if sessionID != "" {
				s.router.unregister(sessionID)
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		case sessionID = <-ready:
			cmdCh = s.router.register(sessionID)
		case cmd := <-chanOrNil(cmdCh):
			if err := stream.Send(cmd); err != nil {
				return err
			}
		}
	}
}

func (s *Server) recvLoop(ctx context.Context, stream pb.Runtime_SessionServer, ready chan<- string) error {
	first := true
	for {
		ev, err := stream.Recv()
		if err != nil {
			return err
		}
		if first {
			ready <- ev.SessionId
			first = false
		}
		if err := s.store.AppendEvent(ctx, ev); err != nil {
			log.Printf("append event seq=%d: %v", ev.Seq, err)
		}
		if s.sink != nil {
			s.sink.Publish(ev)
		}
		if ev.Type == "StoreMemory" {
			var p struct {
				Content   string    `json:"content"`
				Embedding []float64 `json:"embedding"`
			}
			if json.Unmarshal([]byte(ev.Payload), &p) == nil && len(p.Embedding) > 0 {
				if err := s.store.StoreMemory(ctx, ev.SessionId, p.Content, p.Embedding); err != nil {
					log.Printf("store memory %s: %v", ev.SessionId, err)
				}
			}
		}
		// Terminal events: the worker has shipped everything (StoreMemory precedes
		// these in the ordered stream and is already persisted above). Only now is
		// it safe to mark the session done and reap the pod.
		switch ev.Type {
		case "TaskCompleted":
			_ = s.store.SetStatus(ctx, ev.SessionId, "completed")
			s.reap(ev.SessionId)
		case "TaskFailed":
			_ = s.store.SetStatus(ctx, ev.SessionId, "failed")
			s.reap(ev.SessionId)
		}
	}
}

func (s *Server) reap(sessionID string) {
	if s.reaper == nil {
		return
	}
	go func() {
		if err := s.reaper.ReapWorker(context.Background(), sessionID); err != nil {
			log.Printf("reap %s: %v", sessionID, err)
		} else {
			log.Printf("reaped worker for session %s (data persisted)", sessionID)
		}
	}()
}

// chanOrNil returns a nil channel when ch is nil, so the select arm blocks
// forever until the session is registered (avoids a busy spin on a closed/nil ch).
func chanOrNil(ch chan *pb.Command) <-chan *pb.Command {
	if ch == nil {
		return nil
	}
	return ch
}
