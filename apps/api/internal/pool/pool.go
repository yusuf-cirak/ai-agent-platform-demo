// Package pool is the warm-worker pool: pre-started idle workers block in Register
// until the control plane hands them a session (Assign), skipping pod cold-start.
// A worker runs one session then exits; its Deployment restarts it -> it re-registers,
// so the pool self-replenishes. When the pool is empty, callers fall back to a Job.
package pool

import (
	"context"
	"sync"

	"aapcp/internal/pb"
)

type Pool struct {
	mu      sync.Mutex
	waiters []chan *pb.Assignment
}

func New() *Pool { return &Pool{} }

// Wait blocks the calling (idle) worker until it's assigned a session or its context ends.
func (p *Pool) Wait(ctx context.Context) (*pb.Assignment, error) {
	ch := make(chan *pb.Assignment, 1)
	p.mu.Lock()
	p.waiters = append(p.waiters, ch)
	p.mu.Unlock()
	select {
	case a := <-ch:
		return a, nil
	case <-ctx.Done():
		p.remove(ch)
		return nil, ctx.Err()
	}
}

// Assign hands a session to a waiting worker. Returns false if the pool is empty
// (caller should fall back to launching a Job).
func (p *Pool) Assign(a *pb.Assignment) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.waiters) > 0 {
		ch := p.waiters[0]
		p.waiters = p.waiters[1:]
		select {
		case ch <- a:
			return true
		default: // waiter already gone (ctx cancelled) -> skip
		}
	}
	return false
}

// Idle reports how many workers are waiting (for observability).
func (p *Pool) Idle() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.waiters)
}

func (p *Pool) remove(ch chan *pb.Assignment) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, w := range p.waiters {
		if w == ch {
			p.waiters = append(p.waiters[:i], p.waiters[i+1:]...)
			return
		}
	}
}
