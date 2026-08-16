// Package ws is the live viewer hub: multi-viewer fan-out + controller-lock.
// A viewer connects, gets backfilled from Postgres, then tails Redis live.
// One viewer at a time may hold the controller lock and send interventions.
package ws

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"aapcp/internal/auth"

	"aapcp/internal/bus"
	"aapcp/internal/pb"
	"aapcp/internal/runtimesvc"

	"github.com/gorilla/websocket"
)

type StoreReader interface {
	ListEvents(ctx context.Context, sessionID string, afterSeq int64) ([]*pb.Event, error)
	RecordIntervention(ctx context.Context, sessionID, kind, payload string) error
	SessionWorkspace(ctx context.Context, id string) (string, error)
}

type Hub struct {
	store    StoreReader
	broker   *bus.Broker
	router   *runtimesvc.CommandRouter
	upgrader websocket.Upgrader
	locks    *lockMgr
	ctrl     *ctrlLock
	connSeq  atomic.Int64
}

func NewHub(store StoreReader, broker *bus.Broker, router *runtimesvc.CommandRouter) *Hub {
	return &Hub{
		store:    store,
		broker:   broker,
		router:   router,
		locks:    newLockMgr(),
		ctrl:     newCtrlLock(),
		upgrader: websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}, // demo: any origin
	}
}

// clientMsg is what a viewer sends up the socket.
type clientMsg struct {
	Action  string          `json:"action"`            // acquire | release | intervene
	Cmd     string          `json:"cmd,omitempty"`     // pause|resume|cancel|inject_message|approve_tool|reject_tool
	Payload json.RawMessage `json:"payload,omitempty"` // command payload
}

// Watch handles GET /sessions/{id}/watch?last_seq=N
func (h *Hub) Watch(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	if ws, err := h.store.SessionWorkspace(r.Context(), sessionID); err != nil || ws != auth.Scope(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	lastSeq, _ := strconv.ParseInt(r.URL.Query().Get("last_seq"), 10, 64)

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	connID := h.connSeq.Add(1)
	canControl := auth.Role(r.Context()) != "viewer" // viewers may watch, not acquire/intervene
	var writeMu sync.Mutex
	send := func(v any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return conn.WriteJSON(v)
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer conn.Close()
	defer h.locks.releaseIfOwner(sessionID, connID)

	// reader goroutine: control messages (lock + interventions)
	go func() {
		for {
			var m clientMsg
			if err := conn.ReadJSON(&m); err != nil {
				cancel()
				return
			}
			h.handleClientMsg(sessionID, connID, m, canControl, send)
		}
	}()

	send(map[string]any{"type": "control", "role": h.locks.role(sessionID, connID)})
	h.stream(ctx, sessionID, lastSeq, send)
}

func (h *Hub) handleClientMsg(sessionID string, connID int64, m clientMsg, canControl bool, send func(any) error) {
	// viewers are read-only: block every control-lock mutation uniformly (not just acquire).
	switch m.Action {
	case "acquire", "release", "intervene":
		if !canControl {
			send(map[string]any{"type": "control", "action": m.Action, "ok": false, "error": "read-only (viewer)"})
			return
		}
	}
	switch m.Action {
	case "acquire":
		ok := h.locks.acquire(sessionID, connID)
		send(map[string]any{"type": "control", "action": "acquire", "ok": ok, "role": h.locks.role(sessionID, connID)})
	case "release":
		h.locks.releaseIfOwner(sessionID, connID)
		send(map[string]any{"type": "control", "action": "release", "ok": true, "role": "viewer"})
	case "intervene":
		if !h.locks.isOwner(sessionID, connID) {
			send(map[string]any{"type": "control", "action": "intervene", "ok": false, "error": "not controller"})
			return
		}
		payload := string(m.Payload)
		if payload == "" {
			payload = "{}"
		}
		delivered := h.router.Send(sessionID, &pb.Command{Type: m.Cmd, Payload: payload})
		_ = h.store.RecordIntervention(context.Background(), sessionID, m.Cmd, payload)
		send(map[string]any{"type": "control", "action": "intervene", "ok": delivered, "cmd": m.Cmd})
	}
}

// stream backfills from Postgres (durable) then tails Redis (live), deduping by
// seq so the snapshot/tail boundary has no gap and no duplicate.
func (h *Hub) stream(ctx context.Context, sessionID string, lastSeq int64, send func(any) error) {
	cursor := lastSeq
	if events, err := h.store.ListEvents(ctx, sessionID, cursor); err == nil {
		for _, e := range events {
			var payload json.RawMessage = []byte(e.Payload)
			if len(payload) == 0 {
				payload = []byte("{}")
			}
			if send(bus.Frame{Seq: e.Seq, Type: e.Type, Payload: payload, Ts: e.Ts}) != nil {
				return
			}
			cursor = e.Seq
		}
	}

	fromID := "0" // whole retained window; older gaps already covered by backfill
	for {
		if ctx.Err() != nil {
			return
		}
		frames, newID, err := h.broker.Tail(ctx, sessionID, fromID, 5*time.Second)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("tail %s: %v", sessionID, err)
			return
		}
		fromID = newID
		for _, f := range frames {
			if f.Seq <= cursor {
				continue // already sent during backfill or earlier
			}
			if send(f) != nil {
				return
			}
			cursor = f.Seq
		}
	}
}
