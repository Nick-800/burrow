package server

import (
	"net"
	"sync"
	"time"
)

// authLimiter blocks an IP after n failed logins within per.
type authLimiter struct {
	n     int
	per   time.Duration
	clock func() time.Time

	mu    sync.Mutex
	fails map[string][]time.Time
}

func newAuthLimiter(n int, per time.Duration, clock func() time.Time) *authLimiter {
	return &authLimiter{n: n, per: per, clock: clock, fails: map[string][]time.Time{}}
}

// Allow reports whether ip may try to authenticate.
func (l *authLimiter) Allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recentLocked(ip)) < l.n
}

// Fail records a failed attempt from ip.
func (l *authLimiter) Fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fails[ip] = append(l.recentLocked(ip), l.clock())
}

func (l *authLimiter) recentLocked(ip string) []time.Time {
	cutoff := l.clock().Add(-l.per)
	kept := l.fails[ip][:0]
	for _, t := range l.fails[ip] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.fails, ip)
		return nil
	}
	l.fails[ip] = kept
	return kept
}

// hostOnly strips the port from a RemoteAddr.
func hostOnly(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}
