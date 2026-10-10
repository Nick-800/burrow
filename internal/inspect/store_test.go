package inspect

import (
	"testing"
	"time"
)

func add(s *Store, method string) int {
	return s.Begin(&Exchange{Method: method, URL: "/x", Start: time.Now()})
}

func TestStoreWraparound(t *testing.T) {
	s := NewStore(3)
	for range 5 {
		add(s, "GET")
	}
	list := s.List()
	if len(list) != 3 || list[0].ID != 5 || list[1].ID != 4 || list[2].ID != 3 {
		t.Fatalf("ids = %v, want [5 4 3]", ids(list))
	}
	if _, ok := s.Get(1); ok {
		t.Fatal("Get(1) should be gone after wraparound")
	}
	if ex, ok := s.Get(4); !ok || ex.ID != 4 {
		t.Fatalf("Get(4) = %+v, %v", ex, ok)
	}
}

func TestFinishUpdates(t *testing.T) {
	s := NewStore(10)
	id := add(s, "POST")
	s.Finish(id, func(e *Exchange) { e.Status = 201; e.Done = true })
	ex, _ := s.Get(id)
	if ex.Status != 201 || !ex.Done {
		t.Fatalf("got %+v", ex)
	}
	s.Finish(999, func(e *Exchange) { t.Fatal("must not be called for unknown id") })
}

func TestSubscribeReceivesEvents(t *testing.T) {
	s := NewStore(10)
	ch, cancel := s.Subscribe(4)
	defer cancel()
	id := add(s, "GET")
	s.Finish(id, func(e *Exchange) { e.Done = true })
	if e := <-ch; e.ID != id || e.Kind != Added {
		t.Fatalf("first event = %+v", e)
	}
	if e := <-ch; e.ID != id || e.Kind != Updated {
		t.Fatalf("second event = %+v", e)
	}
}

func TestSubscribeNonBlocking(t *testing.T) {
	s := NewStore(10)
	_, cancel := s.Subscribe(1)
	defer cancel()
	done := make(chan struct{})
	go func() {
		for range 100 {
			add(s, "GET")
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Begin blocked on a slow subscriber")
	}
	if s.Dropped() < 99 {
		t.Fatalf("dropped = %d, want >= 99", s.Dropped())
	}
}

func TestUnsubscribeStopsDelivery(t *testing.T) {
	s := NewStore(10)
	ch, cancel := s.Subscribe(4)
	cancel()
	add(s, "GET")
	if _, open := <-ch; open {
		t.Fatal("channel should be closed after cancel")
	}
}

func TestGetReturnsCopy(t *testing.T) {
	s := NewStore(10)
	id := s.Begin(&Exchange{Method: "GET", ReqBody: []byte("abc"), ReqHeader: map[string][]string{"A": {"1"}}})
	ex, _ := s.Get(id)
	ex.ReqBody[0] = 'X'
	ex.ReqHeader["A"][0] = "2"
	ex.Method = "PUT"
	again, _ := s.Get(id)
	if string(again.ReqBody) != "abc" || again.ReqHeader.Get("A") != "1" || again.Method != "GET" {
		t.Fatalf("store mutated through copy: %+v", again)
	}
}

func ids(xs []Exchange) []int {
	out := make([]int, len(xs))
	for i, x := range xs {
		out[i] = x.ID
	}
	return out
}

func TestListOmitsBodies(t *testing.T) {
	s := NewStore(10)
	s.Begin(&Exchange{Method: "POST", ReqBody: []byte("big"), ReqBodySize: 3})
	l := s.List()
	if l[0].ReqBody != nil || l[0].ReqBodySize != 3 {
		t.Fatalf("List should drop bodies but keep sizes: %+v", l[0])
	}
}
