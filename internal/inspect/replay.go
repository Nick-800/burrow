package inspect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
)

var (
	// ErrTruncatedBody means the stored request body is incomplete, so a
	// replay would send something different from the original.
	ErrTruncatedBody = errors.New("request body was truncated when captured; can't replay it exactly")
	// ErrUpgrade means the exchange switched protocols (WebSocket).
	ErrUpgrade = errors.New("websocket upgrades can't be replayed")
)

var hopHeaders = []string{
	"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Proxy-Connection",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

// Replayer resends requests straight to the local app through Handler, which
// should be the same capture → local proxy chain live traffic uses, so
// replays show up in the store.
type Replayer struct {
	Handler http.Handler
}

type replayKey struct{}

type replayInfo struct {
	of    int
	newID int
}

// Replay resends a captured request and returns the new exchange's ID.
func (r *Replayer) Replay(ctx context.Context, ex Exchange) (int, error) {
	if ex.ReqTruncated {
		return 0, ErrTruncatedBody
	}
	if ex.Upgraded {
		return 0, ErrUpgrade
	}
	host := ex.Host
	if host == "" {
		host = "localhost"
	}
	req, err := http.NewRequestWithContext(ctx, ex.Method, "http://"+host+ex.URL, bytes.NewReader(ex.ReqBody))
	if err != nil {
		return 0, fmt.Errorf("rebuild request: %w", err)
	}
	req.Header = ex.ReqHeader.Clone()
	if req.Header == nil {
		req.Header = http.Header{}
	}
	return r.Send(ctx, req, ex.ID)
}

// Send runs req through the handler, recording it as a replay of replayOf
// (0 for a brand-new request), and returns the new exchange's ID.
func (r *Replayer) Send(ctx context.Context, req *http.Request, replayOf int) (int, error) {
	for _, h := range hopHeaders {
		req.Header.Del(h)
	}
	req.RequestURI = ""
	req.RemoteAddr = "127.0.0.1:0"
	if req.Proto == "" {
		req.Proto, req.ProtoMajor, req.ProtoMinor = "HTTP/1.1", 1, 1
	}
	info := &replayInfo{of: replayOf}
	req = req.WithContext(context.WithValue(ctx, replayKey{}, info))
	r.Handler.ServeHTTP(&discardWriter{h: http.Header{}}, req)
	if info.newID == 0 {
		return 0, errors.New("replay was not captured")
	}
	return info.newID, nil
}

// discardWriter is the ResponseWriter for replays: the response is only
// needed in the store, which Capture fills in.
type discardWriter struct{ h http.Header }

func (d *discardWriter) Header() http.Header         { return d.h }
func (d *discardWriter) Write(p []byte) (int, error) { return len(p), nil }
func (d *discardWriter) WriteHeader(int)             {}
func (d *discardWriter) Flush()                      {}
