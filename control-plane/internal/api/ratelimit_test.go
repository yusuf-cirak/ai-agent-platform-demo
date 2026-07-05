package api

import "testing"

func TestSlidingLimiter(t *testing.T) {
	l := &slidingLimiter{hits: map[string][]int64{}, max: 3, windowSec: 60}
	now := int64(1000)
	// first 3 allowed, 4th blocked (same window)
	for i := 0; i < 3; i++ {
		if !l.allow("ip1", now) {
			t.Fatalf("attempt %d should be allowed", i)
		}
	}
	if l.allow("ip1", now) {
		t.Error("4th attempt in window must be blocked")
	}
	// a different key is independent
	if !l.allow("ip2", now) {
		t.Error("different ip must be allowed")
	}
	// after the window slides, ip1 is allowed again
	if !l.allow("ip1", now+61) {
		t.Error("after window, allowed again")
	}
}
