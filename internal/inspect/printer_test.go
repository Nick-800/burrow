package inspect

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }

func (s *syncBuf) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func runPrinter(t *testing.T, asJSON bool) (*Store, *syncBuf) {
	t.Helper()
	s := NewStore(10)
	var out syncBuf
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	p := NewPrinter(&out, asJSON)
	ready := make(chan struct{})
	go func() { defer close(done); p.run(ctx, s, ready) }()
	<-ready
	t.Cleanup(func() { cancel(); <-done })
	return s, &out
}

func finishOne(s *Store) {
	start := time.Date(2026, 9, 16, 14, 2, 11, 0, time.UTC)
	id := s.Begin(&Exchange{Method: "POST", URL: "/webhooks/stripe", Start: start})
	s.Finish(id, func(e *Exchange) {
		e.Status, e.Duration, e.RespBodySize, e.Done = 500, 84*time.Millisecond, 1234, true
	})
}

func waitFor(t *testing.T, out *syncBuf) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s := out.String(); strings.HasSuffix(s, "\n") {
			return s
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("printer wrote nothing")
	return ""
}

func TestPrinterText(t *testing.T) {
	s, out := runPrinter(t, false)
	finishOne(s)
	if got, want := waitFor(t, out), "14:02:11 POST /webhooks/stripe 500 84ms\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestPrinterJSON(t *testing.T) {
	s, out := runPrinter(t, true)
	finishOne(s)
	var m map[string]any
	if err := json.Unmarshal([]byte(waitFor(t, out)), &m); err != nil {
		t.Fatal(err)
	}
	if m["method"] != "POST" || m["url"] != "/webhooks/stripe" || m["status"] != 500.0 ||
		m["duration_ms"] != 84.0 || m["size"] != 1234.0 || m["time"] != "2026-09-16T14:02:11Z" {
		t.Fatalf("got %v", m)
	}
	if _, ok := m["replay_of"]; ok {
		t.Fatalf("replay_of should be omitted for live traffic: %v", m)
	}
}
