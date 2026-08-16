package ws

import (
	"sync"
	"time"
)

// ctrlLock is the "one controller per session" lock for the stateless POST control
// path (the WS lockMgr keys on a live connection; POST has none). Keyed on the
// acquiring user with a lease any control POST renews; a stale lease frees the seat.
// ponytail: userID-keyed lease; move to per-connection if multi-operator contention appears.
type ctrlLock struct {
	mu     sync.Mutex
	owners map[string]ctrlEntry // sessionID -> owner
	lease  time.Duration
	nowFn  func() time.Time
}

type ctrlEntry struct {
	user    string
	expires time.Time
}

func newCtrlLock() *ctrlLock {
	return &ctrlLock{owners: map[string]ctrlEntry{}, lease: 90 * time.Second, nowFn: time.Now}
}

// acquire grabs (or renews) the controller seat for user; false if another live owner holds it.
func (l *ctrlLock) acquire(sessionID, user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, held := l.owners[sessionID]
	if held && e.user != user && e.expires.After(l.nowFn()) {
		return false
	}
	l.owners[sessionID] = ctrlEntry{user: user, expires: l.nowFn().Add(l.lease)}
	return true
}

func (l *ctrlLock) release(sessionID, user string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, held := l.owners[sessionID]; held && e.user == user {
		delete(l.owners, sessionID)
	}
}

// isOwner reports whether user currently holds a live lease.
func (l *ctrlLock) isOwner(sessionID, user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, held := l.owners[sessionID]
	return held && e.user == user && e.expires.After(l.nowFn())
}

func (l *ctrlLock) role(sessionID, user string) string {
	if l.isOwner(sessionID, user) {
		return "controller"
	}
	return "viewer"
}

// expire force-expires a session's lease (test hook / manual override).
func (l *ctrlLock) expire(sessionID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, held := l.owners[sessionID]; held {
		e.expires = l.nowFn().Add(-time.Second)
		l.owners[sessionID] = e
	}
}
