package ws

import "testing"

func TestCtrlLock(t *testing.T) {
	l := newCtrlLock()
	// free -> first user acquires
	if !l.acquire("s1", "userA") {
		t.Fatal("userA should acquire a free lock")
	}
	// same user re-acquires (renew)
	if !l.acquire("s1", "userA") {
		t.Fatal("owner should re-acquire")
	}
	// different user is refused while held
	if l.acquire("s1", "userB") {
		t.Fatal("userB should be refused while userA holds it")
	}
	if l.role("s1", "userA") != "controller" || l.role("s1", "userB") != "viewer" {
		t.Fatal("role mismatch")
	}
	// release frees it
	l.release("s1", "userA")
	if !l.acquire("s1", "userB") {
		t.Fatal("userB should acquire after release")
	}
	// expiry frees it: userB's lease is force-expired, userA takes over
	l.expire("s1")
	if !l.acquire("s1", "userA") {
		t.Fatal("userA should acquire after the lease expired")
	}
}
