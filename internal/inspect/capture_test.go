package inspect

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"
)

func serveCaptured(t *testing.T, s *Store, h http.Handler) string {
	t.Helper()
	srv := httptest.NewServer(Capture(s, DefaultBodyCap)(h))
	t.Cleanup(srv.Close)
	return srv.URL
}

// waitDone waits for exchange id to finish and returns it.
func waitDone(t *testing.T, s *Store, id int) Exchange {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ex, ok := s.Get(id); ok && ex.Done {
			return ex
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("exchange %d never finished", id)
	return Exchange{}
}

func TestCaptureRecordsExchange(t *testing.T) {
	s := NewStore(10)
	u := serveCaptured(t, s, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Reply", "yes")
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, "got %s", body)
	}))
	resp, err := http.Post(u+"/hook?x=1", "application/json", strings.NewReader(`{"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	ex := waitDone(t, s, 1)
	if ex.Method != "POST" || ex.URL != "/hook?x=1" || ex.Status != 201 {
		t.Fatalf("got %s %s %d", ex.Method, ex.URL, ex.Status)
	}
	if string(ex.ReqBody) != `{"a":1}` || ex.ReqBodySize != 7 || ex.ReqHeader.Get("Content-Type") != "application/json" {
		t.Fatalf("request side: %q %d %v", ex.ReqBody, ex.ReqBodySize, ex.ReqHeader)
	}
	if string(ex.RespBody) != `got {"a":1}` || ex.RespHeader.Get("X-Reply") != "yes" {
		t.Fatalf("response side: %q %v", ex.RespBody, ex.RespHeader)
	}
	if ex.Duration <= 0 || ex.Start.IsZero() {
		t.Fatalf("timing not recorded: %+v", ex)
	}
}

func TestCaptureDefaultStatus200(t *testing.T) {
	s := NewStore(10)
	u := serveCaptured(t, s, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "hi")
	}))
	resp, _ := http.Get(u)
	_ = resp.Body.Close()
	if ex := waitDone(t, s, 1); ex.Status != 200 {
		t.Fatalf("status = %d", ex.Status)
	}
}

func TestCapture_LargeBodyIntactStoredTruncated(t *testing.T) {
	s := NewStore(10)
	big := bytes.Repeat([]byte("0123456789abcdef"), 3<<20/16)
	u := serveCaptured(t, s, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write(big)
	}))
	resp, err := http.Post(u, "application/octet-stream", bytes.NewReader(big))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !bytes.Equal(got, big) {
		t.Fatalf("client got %d bytes, want %d intact", len(got), len(big))
	}
	ex := waitDone(t, s, 1)
	if len(ex.RespBody) != DefaultBodyCap || !ex.RespTruncated || ex.RespBodySize != 3<<20 {
		t.Fatalf("resp stored %d bytes truncated=%v size=%d", len(ex.RespBody), ex.RespTruncated, ex.RespBodySize)
	}
	if len(ex.ReqBody) != DefaultBodyCap || !ex.ReqTruncated || ex.ReqBodySize != 3<<20 {
		t.Fatalf("req stored %d bytes truncated=%v size=%d", len(ex.ReqBody), ex.ReqTruncated, ex.ReqBodySize)
	}
}

func TestCaptureFlushPassesThrough(t *testing.T) {
	s := NewStore(10)
	release := make(chan struct{})
	defer close(release)
	u := serveCaptured(t, s, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "first")
		_ = http.NewResponseController(w).Flush()
		<-release
	}))
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	got := make(chan string, 1)
	go func() {
		b := make([]byte, 16)
		n, _ := resp.Body.Read(b)
		got <- string(b[:n])
	}()
	select {
	case g := <-got:
		if g != "first" {
			t.Fatalf("got %q", g)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("flush did not pass through capture")
	}
	if ex, _ := s.Get(1); ex.Done {
		t.Fatal("exchange should still be pending while the handler runs")
	}
}

func TestCaptureWebSocketUpgrade(t *testing.T) {
	// Backend: answers Upgrade with 101 and echoes raw bytes.
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = brw.Flush()
		buf := make([]byte, 64)
		n, _ := brw.Read(buf)
		_, _ = conn.Write(buf[:n])
	}))
	defer backend.Close()
	bu, _ := url.Parse(backend.URL)
	s := NewStore(10)
	front := serveCaptured(t, s, httputil.NewSingleHostReverseProxy(bu))

	conn, err := net.Dial("tcp", strings.TrimPrefix(front, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_, _ = io.WriteString(conn, "GET /ws HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != 101 {
		t.Fatalf("upgrade: %v %v", resp, err)
	}
	_, _ = io.WriteString(conn, "ping")
	buf := make([]byte, 4)
	if _, err := io.ReadFull(br, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("echo = %q, %v", buf, err)
	}
	_ = conn.Close()

	ex := waitDone(t, s, 1)
	if !ex.Upgraded || ex.Status != 101 || len(s.List()) != 1 {
		t.Fatalf("got upgraded=%v status=%d entries=%d", ex.Upgraded, ex.Status, len(s.List()))
	}
}

// The app answers before reading the upload; the proxy's transport keeps
// reading the body in another goroutine while Capture finishes. Run with -race.
func TestCaptureEarlyResponseNoRace(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer app.Close()
	u, _ := url.Parse(app.URL)
	store := NewStore(10)
	front := httptest.NewServer(Capture(store, 1<<20)(httputil.NewSingleHostReverseProxy(u)))
	defer front.Close()
	for range 3 {
		resp, err := http.Post(front.URL+"/upload", "application/octet-stream", bytes.NewReader(make([]byte, 8<<20)))
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
	}
	for _, ex := range store.List() {
		full, _ := store.Get(ex.ID)
		_ = len(full.ReqBody)
	}
}

func TestTeeFreezeStopsRecording(t *testing.T) {
	tee := &teeBody{cap: 100, rc: io.NopCloser(strings.NewReader("abcdefgh"))}
	buf := make([]byte, 4)
	_, _ = tee.Read(buf)
	got, n := tee.freeze()
	_, _ = io.ReadAll(tee)
	if string(got) != "abcd" || n != 4 {
		t.Fatalf("frozen = %q/%d", got, n)
	}
	if again, n2 := tee.freeze(); string(again) != "abcd" || n2 != 4 {
		t.Fatalf("reads after freeze were recorded: %q/%d", again, n2)
	}
}
