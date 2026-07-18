// Package runtimesvc holds the gRPC Runtime service: event ingest + command fan-down.
package runtimesvc

import (
	"sync"

	"aapcp/internal/pb"
)

// CommandRouter maps a session to the live worker's command channel, so REST/WS
// intervention handlers can push a Command to the right in-flight worker.
type CommandRouter struct {
	mu  sync.RWMutex
	chs map[string]chan *pb.Command
}

func NewCommandRouter() *CommandRouter {
	return &CommandRouter{chs: make(map[string]chan *pb.Command)}
}

func (r *CommandRouter) register(sessionID string) chan *pb.Command {
	ch := make(chan *pb.Command, 16)
	r.mu.Lock()
	r.chs[sessionID] = ch
	r.mu.Unlock()
	return ch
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
