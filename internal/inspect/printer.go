package inspect

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// Printer writes one line per finished exchange, as text or JSON.
type Printer struct {
	w      io.Writer
	asJSON bool
}

// NewPrinter returns a Printer writing to w.
func NewPrinter(w io.Writer, asJSON bool) *Printer {
	return &Printer{w: w, asJSON: asJSON}
}

// Run prints exchanges as they finish until ctx ends.
func (p *Printer) Run(ctx context.Context, store *Store) { p.run(ctx, store, nil) }

func (p *Printer) run(ctx context.Context, store *Store, ready chan<- struct{}) {
	events, cancel := store.Subscribe(1024)
	defer cancel()
	if ready != nil {
		close(ready)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-events:
			if e.Kind != Updated {
				continue
			}
			if ex, ok := store.Get(e.ID); ok && ex.Done {
				p.print(ex)
			}
		}
	}
}

type jsonLine struct {
	Time       string `json:"time"`
	Method     string `json:"method"`
	URL        string `json:"url"`
	Status     int    `json:"status"`
	DurationMS int64  `json:"duration_ms"`
	Size       int64  `json:"size"`
	ReplayOf   int    `json:"replay_of,omitempty"`
}

func (p *Printer) print(ex Exchange) {
	if p.asJSON {
		b, _ := json.Marshal(jsonLine{
			Time: ex.Start.Format(time.RFC3339), Method: ex.Method, URL: ex.URL, Status: ex.Status,
			DurationMS: ex.Duration.Milliseconds(), Size: ex.RespBodySize, ReplayOf: ex.ReplayOf,
		})
		_, _ = fmt.Fprintf(p.w, "%s\n", b)
		return
	}
	_, _ = fmt.Fprintf(p.w, "%s %s %s %d %dms\n", ex.Start.Format("15:04:05"), ex.Method, ex.URL, ex.Status, ex.Duration.Milliseconds())
}
