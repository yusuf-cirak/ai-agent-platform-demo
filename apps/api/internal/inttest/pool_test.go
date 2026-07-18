package inttest

import (
	"context"
	"testing"
	"time"

	"aapcp/internal/pb"
	"aapcp/internal/pool"
)

// A waiting worker gets the assigned session; an empty pool reports no waiter.
func TestPool(t *testing.T) {
	p := pool.New()
	if p.Assign(&pb.Assignment{SessionId: "x"}) {
		t.Fatal("assign to empty pool should be false")
	}

	got := make(chan string, 1)
	go func() {
		a, err := p.Wait(context.Background())
		if err != nil {
			got <- "err"
			return
		}
		got <- a.SessionId
	}()

	for p.Idle() == 0 { // wait for the goroutine to park
		time.Sleep(time.Millisecond)
	}
	if !p.Assign(&pb.Assignment{SessionId: "s1"}) {
		t.Fatal("assign to a waiting worker should succeed")
	}
	if id := <-got; id != "s1" {
		t.Fatalf("worker got %q, want s1", id)
	}
	if p.Idle() != 0 {
		t.Fatalf("pool should be empty after assign, idle=%d", p.Idle())
	}
}
