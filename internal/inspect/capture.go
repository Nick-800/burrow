package inspect

import (
	"bufio"
	"io"
	"net"
	"net/http"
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
				ex.ReqBody, ex.ReqBodySize, ex.ReqTruncated = reqTee.buf, reqTee.n, reqTee.n > int64(len(reqTee.buf))
				ex.Status = cw.statusCode()
				ex.RespHeader = cw.header
				if ex.RespHeader == nil {
					ex.RespHeader = w.Header().Clone()
				}
				ex.RespBody, ex.RespBodySize, ex.RespTruncated = cw.body.buf, cw.body.n, cw.body.n > int64(len(cw.body.buf))
				ex.Upgraded = cw.upgraded
				ex.Err = w.Header().Get("X-Burrow-Error")
				ex.Done = true
			})
		})
	}
}

// teeBody keeps the first cap bytes that pass through it and counts all of
// them. It's used both as a request body wrapper and as a response sink.
type teeBody struct {
	rc  io.ReadCloser
	cap int
	buf []byte
	n   int64
}

func (t *teeBody) record(p []byte) {
	t.n += int64(len(p))
	if room := t.cap - len(t.buf); room > 0 {
		t.buf = append(t.buf, p[:min(room, len(p))]...)
	}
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
