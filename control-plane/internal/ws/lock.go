package ws

import "sync"

// lockMgr enforces "many viewers, one controller" per session: at most one
// connection holds the controller lock and may send interventions.
type lockMgr struct {
	mu     sync.Mutex
	owners map[string]int64 // sessionID -> owning connID (absent = free)
}

func newLockMgr() *lockMgr { return &lockMgr{owners: make(map[string]int64)} }

// acquire grabs the lock if free or already held by this conn. Returns success.
func (l *lockMgr) acquire(sessionID string, connID int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if cur, held := l.owners[sessionID]; held && cur != connID {
		return false
	}
	l.owners[sessionID] = connID
	return true
}

func (l *lockMgr) releaseIfOwner(sessionID string, connID int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.owners[sessionID] == connID {
		delete(l.owners, sessionID)
	}
}

func (l *lockMgr) isOwner(sessionID string, connID int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, held := l.owners[sessionID]
	return held && cur == connID
}

func (l *lockMgr) role(sessionID string, connID int64) string {
	if l.isOwner(sessionID, connID) {
		return "controller"
	}
	return "viewer"
}
