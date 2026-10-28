package inspect

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func sampleEx() Exchange {
	return Exchange{
		ID: 3, Method: "POST", URL: "/hook?x=1", Host: "myapp.burrow.example.com",
		ReqHeader: http.Header{"Content-Type": {"application/json"}, "X-Sig": {"abc"}, "Content-Length": {"7"}},
		ReqBody:   []byte(`{"a":1}`),
	}
}

func TestMarshalRawLayout(t *testing.T) {
	got := string(MarshalRaw(sampleEx()))
	want := "POST /hook?x=1 HTTP/1.1\nHost: myapp.burrow.example.com\nContent-Type: application/json\nX-Sig: abc\n\n{\"a\":1}\n"
	if got != want {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
}

func TestRawRoundTrip(t *testing.T) {
	for _, body := range []string{`{"a":1}`, "line\n", ""} {
		ex := sampleEx()
		ex.ReqBody = []byte(body)
		req, err := ParseRaw(MarshalRaw(ex))
		if err != nil {
			t.Fatalf("body %q: %v", body, err)
		}
		got, _ := io.ReadAll(req.Body)
		if req.Method != "POST" || req.URL.RequestURI() != "/hook?x=1" || req.Host != ex.Host ||
			req.Header.Get("X-Sig") != "abc" || string(got) != body {
			t.Fatalf("body %q: round trip gave %s %s host=%s hdr=%v body=%q", body, req.Method, req.URL, req.Host, req.Header, got)
		}
	}
}

func TestParseRawFixesContentLength(t *testing.T) {
	raw := "POST /x HTTP/1.1\nHost: h\nContent-Length: 2\n\n{\"longer\":true}\n"
	req, err := ParseRaw([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(req.Body)
	if string(b) != `{"longer":true}` || req.ContentLength != int64(len(b)) || req.Header.Get("Content-Length") != "15" {
		t.Fatalf("body=%q cl=%d hdr=%q", b, req.ContentLength, req.Header.Get("Content-Length"))
	}
}

func TestParseRawCRLF(t *testing.T) {
	req, err := ParseRaw([]byte("GET /a HTTP/1.1\r\nHost: h\r\nX-A: 1\r\n\r\n"))
	if err != nil || req.Header.Get("X-A") != "1" || req.ContentLength != 0 {
		t.Fatalf("req=%v err=%v", req, err)
	}
}

func TestParseRawError(t *testing.T) {
	cases := map[string]int{
		"garbage\n\n":                       1,
		"GET /a HTTP/1.1\nHost: h\nbad\n\n": 3,
		"":                                  1,
	}
	for raw, line := range cases {
		_, err := ParseRaw([]byte(raw))
		var pe *ParseError
		if !errors.As(err, &pe) || pe.Line != line {
			t.Errorf("%q: err = %v, want ParseError on line %d", raw, err, line)
		}
		if err != nil && !strings.Contains(err.Error(), "line") {
			t.Errorf("%q: error should mention the line: %v", raw, err)
		}
	}
}

func TestParseRawKeepsCRLFInBody(t *testing.T) {
	body := "--b\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\n1\r\n--b--\r\n"
	ex := Exchange{Method: "POST", URL: "/up", Host: "x", ReqHeader: http.Header{"Content-Type": {"multipart/form-data; boundary=b"}}, ReqBody: []byte(body)}
	req, err := ParseRaw(MarshalRaw(ex))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(req.Body)
	if string(got) != body || req.ContentLength != int64(len(body)) {
		t.Fatalf("body changed: %q (len %d), want %q", got, req.ContentLength, body)
	}
}

func TestParseRawCRLFFile(t *testing.T) {
	req, err := ParseRaw([]byte("POST /x HTTP/1.1\r\nHost: h\r\nA: 1\r\n\r\nhello\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(req.Body)
	if string(got) != "hello" || req.Header.Get("A") != "1" || req.Host != "h" {
		t.Fatalf("got body %q header %q host %q", got, req.Header.Get("A"), req.Host)
	}
}
