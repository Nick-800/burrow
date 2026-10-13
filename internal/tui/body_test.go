package tui

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func hdr(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	return h
}

func TestBodyView_JSONPretty(t *testing.T) {
	got := ansi.Strip(renderBody(hdr("Content-Type", "application/json"), []byte(`{"a":1,"b":[true]}`), false, 18, 80))
	if !strings.Contains(got, "{\n  \"a\": 1,\n  \"b\": [\n    true\n  ]\n}") {
		t.Fatalf("not pretty:\n%s", got)
	}
}

func TestBodyView_JSONWithoutContentType(t *testing.T) {
	got := ansi.Strip(renderBody(http.Header{}, []byte(`[1,2]`), false, 5, 80))
	if !strings.Contains(got, "[\n  1,\n  2\n]") {
		t.Fatalf("JSON-looking body should be pretty-printed:\n%s", got)
	}
}

func TestBodyView_Form(t *testing.T) {
	got := ansi.Strip(renderBody(hdr("Content-Type", "application/x-www-form-urlencoded"), []byte("name=Nick&msg=hi+there"), false, 22, 80))
	if !strings.Contains(got, "msg = hi there") || !strings.Contains(got, "name = Nick") {
		t.Fatalf("form not decoded:\n%s", got)
	}
}

func TestBodyView_BinaryAndGzip(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n")
	if got := ansi.Strip(renderBody(hdr("Content-Type", "image/png"), png, false, 8, 80)); !strings.Contains(got, "binary · 8 bytes") {
		t.Fatalf("binary body:\n%s", got)
	}
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	_, _ = w.Write([]byte(`{"a":1}`))
	_ = w.Close()
	got := ansi.Strip(renderBody(hdr("Content-Encoding", "gzip", "Content-Type", "application/json"), gz.Bytes(), false, int64(gz.Len()), 80))
	if !strings.Contains(got, "\"a\": 1") || !strings.Contains(got, "gzip") {
		t.Fatalf("gzip body should be decoded for display:\n%s", got)
	}
}

func TestBodyView_EscapesControlChars(t *testing.T) {
	got := renderBody(hdr("Content-Type", "text/plain"), []byte("hi\x1b[2Jthere\x07"), false, 12, 80)
	if strings.ContainsAny(got, "\x07") || strings.Contains(got, "\x1b[2J") {
		t.Fatalf("control characters must not reach the terminal: %q", got)
	}
}

func TestBodyView_TruncatedFooter(t *testing.T) {
	got := ansi.Strip(renderBody(hdr("Content-Type", "text/plain"), bytes.Repeat([]byte("a"), 1<<20), true, 3<<20, 80))
	if !strings.Contains(got, "… truncated, showing 1.0 MiB of 3.0 MiB") {
		t.Fatalf("missing footer:\n%s", got[len(got)-200:])
	}
}

func TestBodyView_Empty(t *testing.T) {
	if got := ansi.Strip(renderBody(http.Header{}, nil, false, 0, 80)); !strings.Contains(got, "(empty)") {
		t.Fatalf("got %q", got)
	}
}
