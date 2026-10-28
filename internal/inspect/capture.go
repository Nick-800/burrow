package inspect

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

// Capture records every exchange that passes through next into store,
// keeping at most bodyCap bytes of each body. Bodies are copied as they
// stream, so the proxy never waits on the inspector.
func Capture(store *Store, bodyCap int) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			replayOf := 0
			info, _ := r.Context().Value(replayKey{}).(*replayInfo)
			if info != nil {
				replayOf = info.of
			}
			id := store.Begin(&Exchange{
				ReplayOf:  replayOf,
				Start:     start,
				Method:    r.Method,
				URL:       r.URL.RequestURI(),
				Host:      r.Host,
				Proto:     r.Proto,
				ReqHeader: r.Header.Clone(),
			})
			if info != nil {
				info.newID = id
			}
			reqTee := &teeBody{cap: bodyCap}
			if r.Body != nil && r.Body != http.NoBody {
				reqTee.rc = r.Body
				r.Body = reqTee
			}
			cw := &captureWriter{ResponseWriter: w, body: teeBody{cap: bodyCap}}
			next.ServeHTTP(cw, r)

			store.Finish(id, func(ex *Exchange) {
				ex.Duration = time.Since(start)
				// The transport may still be reading the upload if the app
				// answered early; freeze takes what's here and stops recording.
				reqBuf, reqN := reqTee.freeze()
				ex.ReqBody, ex.ReqBodySize, ex.ReqTruncated = reqBuf, reqN, reqN > int64(len(reqBuf))
				ex.Status = cw.statusCode()
				ex.RespHeader = cw.header
				if ex.RespHeader == nil {
					ex.RespHeader = w.Header().Clone()
				}
				respBuf, respN := cw.body.freeze()
				ex.RespBody, ex.RespBodySize, ex.RespTruncated = respBuf, respN, respN > int64(len(respBuf))
				ex.Upgraded = cw.upgraded
				ex.Err = w.Header().Get("X-Burrow-Error")
				ex.Done = true
			})
		})
	}
}

// teeBody keeps the first cap bytes that pass through it and counts all of
// them. It's used both as a request body wrapper and as a response sink.
// After freeze it passes bytes through without recording them.
type teeBody struct {
	rc  io.ReadCloser
	cap int

	mu     sync.Mutex
	buf    []byte
	n      int64
	frozen bool
}

func (t *teeBody) record(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.frozen {
		return
	}
	t.n += int64(len(p))
	if room := t.cap - len(t.buf); room > 0 {
		t.buf = append(t.buf, p[:min(room, len(p))]...)
	}
}

// freeze stops recording and returns what was kept and the total seen. The
// returned slice is never appended to again.
func (t *teeBody) freeze() ([]byte, int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.frozen = true
	return t.buf, t.n
}

func (t *teeBody) Read(p []byte) (int, error) {
	n, err := t.rc.Read(p)
	t.record(p[:n])
	return n, err
}

func (t *teeBody) Close() error { return t.rc.Close() }

type captureWriter struct {
	http.ResponseWriter
	status   int
	header   http.Header
	body     teeBody
	upgraded bool
}

func (w *captureWriter) WriteHeader(code int) {
	if w.status == 0 && code >= 200 {
		w.status = code
		w.header = w.ResponseWriter.Header().Clone()
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *captureWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(p)
	w.body.record(p[:n])
	return n, err
}

func (w *captureWriter) statusCode() int {
	switch {
	case w.upgraded:
		return http.StatusSwitchingProtocols
	case w.status == 0:
		return http.StatusOK
	default:
		return w.status
	}
}

// FlushError passes flushes through so streaming responses aren't held back.
func (w *captureWriter) FlushError() error {
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// Hijack marks the exchange as upgraded (WebSocket) and hands over the conn.
func (w *captureWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, brw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.upgraded = true
		w.header = w.ResponseWriter.Header().Clone()
	}
	return conn, brw, err
}

// Unwrap exposes the underlying writer to http.ResponseController.
func (w *captureWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
