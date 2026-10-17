package inspect

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// ParseError points at the line of an edited request that doesn't parse.
type ParseError struct {
	Line int
	Msg  string
}

func (e *ParseError) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

// MarshalRaw writes ex's request as editable HTTP text: request line, Host,
// sorted headers (Content-Length is recomputed on parse, so it's left out),
// a blank line, then the body followed by one newline.
func MarshalRaw(ex Exchange) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s %s HTTP/1.1\n", ex.Method, ex.URL)
	if ex.Host != "" {
		fmt.Fprintf(&b, "Host: %s\n", ex.Host)
	}
	keys := make([]string, 0, len(ex.ReqHeader))
	for k := range ex.ReqHeader {
		if k != "Content-Length" && k != "Host" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range ex.ReqHeader[k] {
			fmt.Fprintf(&b, "%s: %s\n", k, v)
		}
	}
	b.WriteByte('\n')
	b.Write(ex.ReqBody)
	b.WriteByte('\n')
	return b.Bytes()
}

// ParseRaw reads text written by MarshalRaw (and edited). Line endings may
// be LF or CRLF. The single newline MarshalRaw adds after the body is
// removed, and Content-Length is set from the actual body.
func ParseRaw(raw []byte) (*http.Request, error) {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	head, body, found := strings.Cut(text, "\n\n")
	if !found {
		head, body = strings.TrimSuffix(text, "\n"), ""
	}
	body = strings.TrimSuffix(body, "\n")

	lines := strings.Split(head, "\n")
	if f := strings.Fields(lines[0]); len(f) != 3 || !strings.HasPrefix(f[2], "HTTP/") {
		return nil, &ParseError{Line: 1, Msg: "expected METHOD PATH HTTP/1.1"}
	}
	kept := lines[:1]
	for i, l := range lines[1:] {
		name, _, ok := strings.Cut(l, ":")
		if !ok || strings.TrimSpace(name) == "" || strings.ContainsAny(name, " \t") {
			return nil, &ParseError{Line: i + 2, Msg: fmt.Sprintf("expected \"Name: value\", got %q", l)}
		}
		switch strings.ToLower(name) {
		case "content-length", "transfer-encoding":
			continue
		}
		kept = append(kept, l)
	}
	req, err := http.ReadRequest(bufio.NewReader(strings.NewReader(strings.Join(kept, "\r\n") + "\r\n\r\n")))
	if err != nil {
		return nil, &ParseError{Line: 1, Msg: err.Error()}
	}
	req.Body = io.NopCloser(strings.NewReader(body))
	req.ContentLength = int64(len(body))
	if len(body) > 0 || req.Method == http.MethodPost || req.Method == http.MethodPut || req.Method == http.MethodPatch {
		req.Header.Set("Content-Length", strconv.Itoa(len(body)))
	}
	return req, nil
}
