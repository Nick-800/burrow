package client

import (
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"

	"github.com/Nick-800/burrow/internal/pages"
)

var forwardedHeaders = []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"}

// newLocalProxy forwards tunnel requests to target ("host:port"). hostHeader
// "rewrite" sends Host: target; anything else keeps the public host.
func newLocalProxy(target, hostHeader string, errLog *log.Logger) http.Handler {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&url.URL{Scheme: "http", Host: target})
			if hostHeader != "rewrite" {
				pr.Out.Host = pr.In.Host
			}
			// The server already set these; ReverseProxy strips them before
			// Rewrite, so put the server's values back.
			for _, h := range forwardedHeaders {
				if v := pr.In.Header.Values(h); len(v) > 0 {
					pr.Out.Header[h] = v
				}
			}
		},
		FlushInterval: -1,
		ErrorLog:      errLog,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			pages.LocalDown(w, target)
		},
	}
}
