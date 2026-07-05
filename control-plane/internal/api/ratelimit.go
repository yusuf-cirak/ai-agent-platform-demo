package api

import (
	"net"
	"net/http"
	"sync"
	"time"
)

// slidingLimiter is a tiny per-key sliding-window limiter for auth endpoints (brute-force /
// credential-stuffing brake). In-memory + per-process — fine for a single instance; a
// multi-instance deploy would want a shared store, but this is strictly better than nothing.
type slidingLimiter struct {
	mu        sync.Mutex
	hits      map[string][]int64
	max       int
	windowSec int64
}

var authLimiter = &slidingLimiter{hits: map[string][]int64{}, max: 10, windowSec: 60}

func (l *slidingLimiter) allow(key string, nowSec int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cut := nowSec - l.windowSec
	kept := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if t > cut {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.max {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, nowSec)
	return true
}

func clientIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// authRateOK brakes brute force on login/signup; writes 429 + returns false when over.
func (a *API) authRateOK(w http.ResponseWriter, r *http.Request) bool {
	if !authLimiter.allow(clientIP(r), time.Now().Unix()) {
		http.Error(w, "too many attempts — slow down", http.StatusTooManyRequests)
		return false
	}
	return true
}
