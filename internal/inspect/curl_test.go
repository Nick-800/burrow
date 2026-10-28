package inspect

import (
	"net/http"
	"strings"
	"testing"
)

func TestCurlBasic(t *testing.T) {
	ex := Exchange{Method: "POST", URL: "/hook?x=1", ReqHeader: http.Header{"Content-Type": {"application/json"}}, ReqBody: []byte(`{"a":1}`), ReqBodySize: 7}
	got := Curl(ex, "https://myapp.burrow.example.com")
	want := "curl -X POST 'https://myapp.burrow.example.com/hook?x=1' \\\n  -H 'Content-Type: application/json' \\\n  --data-binary $'{\"a\":1}'"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestCurlGetHasNoMethodOrBody(t *testing.T) {
	got := Curl(Exchange{Method: "GET", URL: "/"}, "https://h")
	if got != "curl 'https://h/'" {
		t.Fatalf("got %q", got)
	}
}

func TestCurlQuotesSingleQuote(t *testing.T) {
	ex := Exchange{Method: "POST", URL: "/a", ReqHeader: http.Header{"X-Note": {"it's"}}, ReqBody: []byte("it's\nfine\\"), ReqBodySize: 10}
	got := Curl(ex, "https://h")
	if !strings.Contains(got, `-H 'X-Note: it'\''s'`) || !strings.Contains(got, `--data-binary $'it\'s\nfine\\'`) {
		t.Fatalf("got\n%s", got)
	}
}

func TestCurlSkipsHopHeaders(t *testing.T) {
	ex := Exchange{Method: "GET", URL: "/", ReqHeader: http.Header{
		"Connection": {"keep-alive"}, "Content-Length": {"0"}, "X-Forwarded-For": {"1.2.3.4"},
		"Accept-Encoding": {"gzip"}, "Authorization": {"Bearer t"},
	}}
	got := Curl(ex, "https://h")
	for _, bad := range []string{"Connection", "Content-Length", "X-Forwarded-For", "Accept-Encoding"} {
		if strings.Contains(got, bad) {
			t.Errorf("%s should be skipped:\n%s", bad, got)
		}
	}
	if !strings.Contains(got, "Authorization: Bearer t") {
		t.Fatalf("Authorization should be kept:\n%s", got)
	}
}

func TestCurlBinaryBodyOmitted(t *testing.T) {
	got := Curl(Exchange{Method: "PUT", URL: "/f", ReqBody: []byte{0x89, 'P', 0, 1}, ReqBodySize: 4}, "https://h")
	if !strings.Contains(got, "# binary body (4 bytes) omitted") || strings.Contains(got, "--data") {
		t.Fatalf("got\n%s", got)
	}
}

func TestCurlTruncatedBodyOmitted(t *testing.T) {
	got := Curl(Exchange{Method: "POST", URL: "/", ReqBody: []byte("aaa"), ReqBodySize: 3 << 20, ReqTruncated: true}, "https://h")
	if !strings.Contains(got, "# body truncated when captured (3145728 bytes) omitted") || strings.Contains(got, "--data") {
		t.Fatalf("got\n%s", got)
	}
}

// A visitor controls the method; it must never reach the shell unquoted.
func TestCurlQuotesHostileMethod(t *testing.T) {
	ex := Exchange{Method: "`touch$IFS$HOME.pwned`|true", URL: "/x", ReqHeader: http.Header{}}
	got := Curl(ex, "https://a.example")
	if !strings.Contains(got, "-X '`touch$IFS$HOME.pwned`|true' ") {
		t.Fatalf("method not quoted:\n%s", got)
	}
	if got := Curl(Exchange{Method: "PATCH", URL: "/", ReqHeader: http.Header{}}, "https://a.example"); !strings.HasPrefix(got, "curl -X PATCH ") {
		t.Fatalf("plain methods stay readable: %s", got)
	}
}
