// Package inspect captures, stores and replays requests flowing through a
// tunnel.
package inspect

import (
	"bytes"
	"net/http"
	"time"
)

const (
	// DefaultCapacity is how many exchanges the inspector keeps.
	DefaultCapacity = 500
	// DefaultBodyCap is the most bytes of each body stored.
	DefaultBodyCap = 1 << 20
)

// Exchange is one request/response pair seen by the client.
type Exchange struct {
	ID       int
	Start    time.Time
	Duration time.Duration
	Method   string
	URL      string // request URI as received, e.g. /hook?x=1
	Host     string
	Proto    string

	ReqHeader    http.Header
	ReqBody      []byte // first DefaultBodyCap bytes
	ReqBodySize  int64  // total bytes seen
	ReqTruncated bool

	Status        int
	RespHeader    http.Header
	RespBody      []byte
	RespBodySize  int64
	RespTruncated bool

	Err      string
	ReplayOf int  // ID this is a replay of, 0 for live traffic
	Upgraded bool // switched protocols (WebSocket)
	Done     bool
}

func (e *Exchange) clone(withBodies bool) Exchange {
	c := *e
	c.ReqHeader = e.ReqHeader.Clone()
	c.RespHeader = e.RespHeader.Clone()
	if withBodies {
		c.ReqBody = bytes.Clone(e.ReqBody)
		c.RespBody = bytes.Clone(e.RespBody)
	} else {
		c.ReqBody, c.RespBody = nil, nil
	}
	return c
}
