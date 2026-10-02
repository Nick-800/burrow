package protocol

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
)

type pipeRW struct {
	io.Reader
	io.Writer
}

func TestRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	c := NewConn(&pipeRW{&buf, &buf})
	want := Msg{Type: TypeHello, Version: Version, Token: "t0k", Subdomain: "myapp", Resume: "sess-1"}
	if err := c.Send(want); err != nil {
		t.Fatalf("send: %v", err)
	}
	got, err := c.Recv()
	if err != nil {
		t.Fatalf("recv: %v", err)
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestRecvRejectsLongLine(t *testing.T) {
	line := `{"type":"hello","token":"` + strings.Repeat("a", 65*1024) + "\"}\n"
	c := NewConn(&pipeRW{strings.NewReader(line), io.Discard})
	_, err := c.Recv()
	if !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("err = %v, want ErrLineTooLong", err)
	}
}

func TestRecvUnknownTypeIsReturned(t *testing.T) {
	c := NewConn(&pipeRW{strings.NewReader(`{"type":"wat"}` + "\n"), io.Discard})
	m, err := c.Recv()
	if err != nil {
		t.Fatalf("recv: %v", err)
	}
	if m.Type != "wat" {
		t.Fatalf("type = %q, want wat", m.Type)
	}
}

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func TestSendConcurrent(t *testing.T) {
	var out lockedBuf
	c := NewConn(&pipeRW{strings.NewReader(""), &out})
	var wg sync.WaitGroup
	for range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := c.Send(Msg{Type: TypePing}); err != nil {
				t.Errorf("send: %v", err)
			}
		}()
	}
	wg.Wait()
	r := NewConn(&pipeRW{&out.b, io.Discard})
	for i := range 100 {
		m, err := r.Recv()
		if err != nil || m.Type != TypePing {
			t.Fatalf("msg %d: %+v, %v", i, m, err)
		}
	}
}
