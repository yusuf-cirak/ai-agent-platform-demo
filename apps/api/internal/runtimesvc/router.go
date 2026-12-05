// Package runtimesvc holds the gRPC Runtime service: event ingest + command fan-down.
package runtimesvc

import (
	"sync"
	"time"

	"aapcp/internal/pb"
)

// CommandRouter maps a session to the live worker's command channel, so REST/WS
// intervention handlers can push a Command to the right in-flight worker.
type CommandRouter struct {
	mu      sync.RWMutex
	chs     map[string]chan *pb.Command
	pending map[string]*pb.Command // held for a worker that has not connected yet (SendWhenReady)
}

func NewCommandRouter() *CommandRouter {
	return &CommandRouter{chs: make(map[string]chan *pb.Command), pending: make(map[string]*pb.Command)}
}

func (r *CommandRouter) register(sessionID string) chan *pb.Command {
	ch := make(chan *pb.Command, 16)
	r.mu.Lock()
	r.chs[sessionID] = ch
	if cmd, ok := r.pending[sessionID]; ok {
		delete(r.pending, sessionID)
		ch <- cmd // fresh buffered channel: never blocks
	}
	r.mu.Unlock()
	return ch
}

// pendingTTL bounds how long SendWhenReady holds a command for a worker that never connects.
var pendingTTL = 10 * time.Minute

// SendWhenReady delivers cmd to the session's worker — now if it is connected, otherwise as
// soon as it connects. One held command per session (the first message's files), dropped
// after pendingTTL.
// shortcut: held in memory, so it is lost on a control-plane restart and not shared between
// replicas; move it to Redis when the control plane runs replicated.
func (r *CommandRouter) SendWhenReady(sessionID string, cmd *pb.Command) {
	r.mu.Lock()
	ch, ok := r.chs[sessionID]
	if !ok {
		r.pending[sessionID] = cmd
	}
	r.mu.Unlock()
	if ok {
		select {
		case ch <- cmd:
		default:
		}
		return
	}
	time.AfterFunc(pendingTTL, func() {
		r.mu.Lock()
		if r.pending[sessionID] == cmd {
			delete(r.pending, sessionID)
		}
		r.mu.Unlock()
	})
}

func (r *CommandRouter) unregister(sessionID string) {
	r.mu.Lock()
	if ch, ok := r.chs[sessionID]; ok {
		delete(r.chs, sessionID)
		close(ch)
	}
	r.mu.Unlock()
}

// Send delivers a command to a connected worker. Returns false if no live worker.
func (r *CommandRouter) Send(sessionID string, cmd *pb.Command) bool {
	r.mu.RLock()
	ch, ok := r.chs[sessionID]
	r.mu.RUnlock()
	if !ok {
		return false
	}
	select {
	case ch <- cmd:
		return true
	default:
		return false // worker backlogged; drop rather than block the API
	}
}
