package inspect

import (
	"sync"
	"sync/atomic"
)

// EventKind says whether an exchange is new or changed.
type EventKind int

const (
	Added EventKind = iota
	Updated
)

// Event tells subscribers which exchange changed.
type Event struct {
	ID   int
	Kind EventKind
}

// Store is a fixed-size ring of exchanges. Writers never block on readers: a
// subscriber whose channel is full misses the event.
type Store struct {
	mu     sync.Mutex
	cap    int
	ring   []*Exchange // oldest first
	byID   map[int]*Exchange
	nextID int
	subs   map[int]chan Event
	subID  int

	dropped atomic.Uint64
}

// NewStore keeps the last capacity exchanges.
func NewStore(capacity int) *Store {
	if capacity <= 0 {
		capacity = DefaultCapacity
	}
	return &Store{cap: capacity, byID: map[int]*Exchange{}, subs: map[int]chan Event{}}
}

// Begin stores ex, assigns its ID and returns it.
func (s *Store) Begin(ex *Exchange) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	ex.ID = s.nextID
	if len(s.ring) == s.cap {
		delete(s.byID, s.ring[0].ID)
		s.ring[0] = nil
		s.ring = s.ring[1:]
	}
	s.ring = append(s.ring, ex)
	s.byID[ex.ID] = ex
	s.emitLocked(Event{ID: ex.ID, Kind: Added})
	return ex.ID
}

// Finish applies fn to exchange id under the store lock. Unknown (evicted)
// ids are ignored.
func (s *Store) Finish(id int, fn func(*Exchange)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ex, ok := s.byID[id]
	if !ok {
		return
	}
	fn(ex)
	s.emitLocked(Event{ID: id, Kind: Updated})
}

// Get returns a full copy of exchange id, bodies included.
func (s *Store) Get(id int) (Exchange, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ex, ok := s.byID[id]
	if !ok {
		return Exchange{}, false
	}
	return ex.clone(true), true
}

// List returns copies of every exchange, newest first, without bodies (sizes
// and truncation flags are kept). Use Get for bodies.
func (s *Store) List() []Exchange {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Exchange, len(s.ring))
	for i, ex := range s.ring {
		out[len(s.ring)-1-i] = ex.clone(false)
	}
	return out
}

// Subscribe returns a channel of change events and a cancel func that closes it.
func (s *Store) Subscribe(buf int) (<-chan Event, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.subID++
	id := s.subID
	ch := make(chan Event, buf)
	s.subs[id] = ch
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.subs, id)
			close(ch)
		})
	}
}

// Dropped counts events subscribers missed because their channel was full.
func (s *Store) Dropped() uint64 { return s.dropped.Load() }

func (s *Store) emitLocked(e Event) {
	for _, ch := range s.subs {
		select {
		case ch <- e:
		default:
			s.dropped.Add(1)
		}
	}
}
