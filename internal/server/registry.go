package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

var (
	// ErrTaken means another token holds the subdomain (live or in grace).
	ErrTaken = errors.New("subdomain is taken")
	// ErrLimit means the token already holds the maximum number of tunnels.
	ErrLimit = errors.New("too many tunnels for this token")
)

// State describes what the registry knows about a subdomain.
type State int

const (
	StateNone  State = iota // nobody holds it
	StateLive               // a connected client holds it
	StateGrace              // its client dropped; held for a reconnect
)

func (s State) String() string {
	switch s {
	case StateLive:
		return "live"
	case StateGrace:
		return "grace"
	default:
		return "none"
	}
}

// Tunnel is one client's claim on a subdomain. Open and Close are supplied by
// the session that owns it, which keeps the registry free of network code.
type Tunnel struct {
	ID        string
	Token     string
	Subdomain string
	// Open opens a new stream to the client for one proxied connection.
	Open func(ctx context.Context) (net.Conn, error)
	// Close tells the client why it is being dropped and closes the session.
	Close func(code, msg string)

	rt    *http.Transport // round-trips public requests over this tunnel's streams
	slots chan struct{}   // limits concurrent proxied requests
}

type entry struct {
	t          *Tunnel
	graceUntil time.Time // zero while live
}

// Registry maps subdomains to tunnels. Ownership is by token: the token that
// holds a name can always take it back, from grace or from a live (possibly
// stale) session.
type Registry struct {
	clock       func() time.Time
	grace       time.Duration
	maxPerToken int

	mu      sync.Mutex
	entries map[string]*entry
}

// NewRegistry creates a registry. grace is how long a dropped client's name is
// held; maxPerToken caps live+grace names per token (0 = unlimited).
func NewRegistry(clock func() time.Time, grace time.Duration, maxPerToken int) *Registry {
	return &Registry{clock: clock, grace: grace, maxPerToken: maxPerToken, entries: map[string]*entry{}}
}

// Claim registers t under t.Subdomain. If the same token held it live, the old
// tunnel is returned so the caller can close it with CodeReplaced. If resumeID
// matches the previous holder's ID, t keeps that ID.
func (r *Registry) Claim(t *Tunnel, resumeID string) (replaced *Tunnel, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock()

	e := r.entries[t.Subdomain]
	if e != nil && r.expired(e, now) {
		delete(r.entries, t.Subdomain)
		e = nil
	}
	if e != nil && e.t.Token != t.Token {
		return nil, ErrTaken
	}
	if e == nil && r.maxPerToken > 0 && r.countLocked(t.Token, now) >= r.maxPerToken {
		return nil, ErrLimit
	}

	if e != nil {
		if e.graceUntil.IsZero() {
			replaced = e.t
		}
		if resumeID != "" && e.t.ID == resumeID {
			t.ID = resumeID
		}
	}
	if t.ID == "" {
		t.ID = newID()
	}
	r.entries[t.Subdomain] = &entry{t: t}
	return replaced, nil
}

// Release moves t's subdomain into grace. It does nothing if t was replaced.
func (r *Registry) Release(t *Tunnel) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.entries[t.Subdomain]; e != nil && e.t == t && e.graceUntil.IsZero() {
		e.graceUntil = r.clock().Add(r.grace)
	}
}

// Lookup returns the tunnel for sub and its state. Expired grace entries are
// reported as StateNone even before Sweep removes them.
func (r *Registry) Lookup(sub string) (*Tunnel, State) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.entries[sub]
	switch {
	case e == nil || r.expired(e, r.clock()):
		return nil, StateNone
	case e.graceUntil.IsZero():
		return e.t, StateLive
	default:
		return e.t, StateGrace
	}
}

// Sweep drops expired grace entries.
func (r *Registry) Sweep() {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock()
	for sub, e := range r.entries {
		if r.expired(e, now) {
			delete(r.entries, sub)
		}
	}
}

// Live returns every tunnel currently connected.
func (r *Registry) Live() []*Tunnel {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*Tunnel
	for _, e := range r.entries {
		if e.graceUntil.IsZero() {
			out = append(out, e.t)
		}
	}
	return out
}

func (r *Registry) expired(e *entry, now time.Time) bool {
	return !e.graceUntil.IsZero() && !now.Before(e.graceUntil)
}

func (r *Registry) countLocked(token string, now time.Time) int {
	n := 0
	for _, e := range r.entries {
		if e.t.Token == token && !r.expired(e, now) {
			n++
		}
	}
	return n
}

func newID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
