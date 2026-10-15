package inspect

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

// replayRig is a store, a backend, and the same capture→proxy chain the
// client uses, plus a front server for "live" traffic.
type replayRig struct {
	store   *Store
	hits    atomic.Int32
	lastReq atomic.Pointer[http.Request]
	bodies  chan string
	chain   http.Handler
	front   string
}

func newReplayRig(t *testing.T) *replayRig {
	t.Helper()
	r := &replayRig{store: NewStore(10), bodies: make(chan string, 10)}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.hits.Add(1)
		b, _ := io.ReadAll(req.Body)
		r.lastReq.Store(req)
		r.bodies <- string(b)
		_, _ = io.WriteString(w, "ok:"+string(b))
	}))
	t.Cleanup(backend.Close)
	bu, _ := url.Parse(backend.URL)
	r.chain = Capture(r.store, DefaultBodyCap)(httputil.NewSingleHostReverseProxy(bu))
	front := httptest.NewServer(r.chain)
	t.Cleanup(front.Close)
	r.front = front.URL
	return r
}

func (r *replayRig) live(t *testing.T, body string) Exchange {
	t.Helper()
	resp, err := http.Post(r.front+"/hook?x=1", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	<-r.bodies
	return waitDone(t, r.store, 1)
}

func TestReplayHitsBackendAndRecords(t *testing.T) {
	r := newReplayRig(t)
	orig := r.live(t, `{"n":1}`)
	rp := &Replayer{Handler: r.chain}
	newID, err := rp.Replay(context.Background(), orig)
	if err != nil {
		t.Fatal(err)
	}
	if got := <-r.bodies; got != `{"n":1}` || r.hits.Load() != 2 {
		t.Fatalf("backend got %q, hits %d", got, r.hits.Load())
	}
	ex := waitDone(t, r.store, newID)
	if ex.ReplayOf != orig.ID || ex.Method != "POST" || ex.URL != "/hook?x=1" || string(ex.ReqBody) != `{"n":1}` || string(ex.RespBody) != `ok:{"n":1}` {
		t.Fatalf("replay exchange = %+v", ex)
	}
	if req := r.lastReq.Load(); req.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("headers not replayed: %v", req.Header)
	}
}

func TestReplayRefusesTruncated(t *testing.T) {
	rp := &Replayer{Handler: http.NotFoundHandler()}
	_, err := rp.Replay(context.Background(), Exchange{ID: 1, Method: "POST", URL: "/", ReqTruncated: true})
	if !errors.Is(err, ErrTruncatedBody) {
		t.Fatalf("err = %v, want ErrTruncatedBody", err)
	}
}

func TestReplayRefusesUpgrade(t *testing.T) {
	rp := &Replayer{Handler: http.NotFoundHandler()}
	_, err := rp.Replay(context.Background(), Exchange{ID: 1, Method: "GET", URL: "/ws", Upgraded: true})
	if !errors.Is(err, ErrUpgrade) {
		t.Fatalf("err = %v, want ErrUpgrade", err)
	}
}

func TestReplayDropsHopByHopHeaders(t *testing.T) {
	r := newReplayRig(t)
	rp := &Replayer{Handler: r.chain}
	ex := Exchange{ID: 7, Method: "GET", URL: "/", Host: "myapp.example", ReqHeader: http.Header{
		"Connection": {"close"}, "Keep-Alive": {"5"}, "X-Keep": {"yes"},
	}}
	if _, err := rp.Replay(context.Background(), ex); err != nil {
		t.Fatal(err)
	}
	<-r.bodies
	req := r.lastReq.Load()
	if req.Header.Get("Keep-Alive") != "" || req.Header.Get("X-Keep") != "yes" {
		t.Fatalf("backend headers = %v", req.Header)
	}
}

func TestLiveTrafficIsNotMarkedReplay(t *testing.T) {
	r := newReplayRig(t)
	req, _ := http.NewRequest(http.MethodGet, r.front+"/", nil)
	req.Header.Set("X-Burrow-Replay", "3") // a visitor can't fake a replay
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	<-r.bodies
	if ex := waitDone(t, r.store, 1); ex.ReplayOf != 0 {
		t.Fatalf("ReplayOf = %d, want 0", ex.ReplayOf)
	}
}
