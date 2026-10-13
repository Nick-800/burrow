package tui

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// renderBody turns a captured body into display text: JSON and forms are
// pretty-printed, gzip/deflate is decoded for display only, binary data and
// control characters never reach the terminal.
func renderBody(h http.Header, b []byte, truncated bool, size int64, width int) string {
	if size == 0 && len(b) == 0 {
		return styleDim.Render("(empty)")
	}
	var notes []string
	switch enc := strings.ToLower(h.Get("Content-Encoding")); enc {
	case "gzip", "deflate":
		if dec, err := decode(enc, b); err == nil {
			b = dec
			notes = append(notes, fmt.Sprintf("decoded from %s", enc))
		} else {
			return styleDim.Render(fmt.Sprintf("%s-encoded · %d bytes (can't decode%s)", enc, size, truncatedNote(truncated)))
		}
	}
	text, ok := pretty(h.Get("Content-Type"), b)
	if !ok {
		return styleDim.Render(fmt.Sprintf("binary · %d bytes", size))
	}
	var out strings.Builder
	for _, n := range notes {
		out.WriteString(styleDim.Render("("+n+")") + "\n")
	}
	out.WriteString(ansi.Hardwrap(sanitize(text), max(width, 20), true))
	if truncated {
		out.WriteString("\n" + styleWarn.Render(fmt.Sprintf("… truncated, showing %s of %s", mib(int64(len(b))), mib(size))))
	}
	return out.String()
}

func truncatedNote(t bool) string {
	if t {
		return ", body was truncated"
	}
	return ""
}

func mib(n int64) string { return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20)) }

func decode(enc string, b []byte) ([]byte, error) {
	var r io.ReadCloser
	var err error
	if enc == "gzip" {
		r, err = gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
	} else {
		r = flate.NewReader(bytes.NewReader(b))
	}
	defer func() { _ = r.Close() }()
	return io.ReadAll(io.LimitReader(r, 8<<20))
}

// pretty formats b by content type; ok is false for binary data.
func pretty(contentType string, b []byte) (string, bool) {
	if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
		return "", false
	}
	mt, _, _ := mime.ParseMediaType(contentType)
	trimmed := bytes.TrimSpace(b)
	looksJSON := len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')
	if strings.HasSuffix(mt, "json") || (mt == "" && looksJSON) {
		var buf bytes.Buffer
		if json.Indent(&buf, trimmed, "", "  ") == nil {
			return buf.String(), true
		}
	}
	if mt == "application/x-www-form-urlencoded" {
		if vals, err := url.ParseQuery(string(b)); err == nil {
			keys := make([]string, 0, len(vals))
			for k := range vals {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			var lines []string
			for _, k := range keys {
				for _, v := range vals[k] {
					lines = append(lines, k+" = "+v)
				}
			}
			return strings.Join(lines, "\n"), true
		}
	}
	return string(b), true
}

// sanitize replaces control characters (other than newline and tab) so
// bodies can't move the cursor or clear the screen.
func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return '�'
		}
		return r
	}, s)
}
