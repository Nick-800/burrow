// Package pages renders burrow's own small HTML error pages.
package pages

import (
	"fmt"
	"html"
	"net/http"
)

// Write writes a small branded error page. code goes in X-Burrow-Error so
// clients and tests can tell burrow's own errors from the app's.
func Write(w http.ResponseWriter, status int, code, title, line string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Burrow-Error", code)
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>%[1]s · burrow</title>
<style>body{font:16px/1.5 system-ui,sans-serif;background:#16130f;color:#e8e0d4;display:grid;place-items:center;min-height:100vh;margin:0}
main{max-width:32rem;padding:2rem}h1{font-size:1.4rem;margin:0 0 .5rem}p{color:#b3a899;margin:0}code{color:#e0a96d}</style>
<main><h1>%[1]s</h1><p>%[2]s</p></main>
`, html.EscapeString(title), line)
}

// NoTunnel is the 404 for hosts with no tunnel.
func NoTunnel(w http.ResponseWriter, host string) {
	Write(w, http.StatusNotFound, "no_tunnel", "No tunnel here",
		"Nothing is connected at <code>"+html.EscapeString(host)+"</code>.")
}

// Reconnecting is the 502 while a tunnel's client is away.
func Reconnecting(w http.ResponseWriter) {
	Write(w, http.StatusBadGateway, "reconnecting", "Tunnel reconnecting",
		"The client for this address dropped and should be back shortly. Try again in a few seconds.")
}

// LocalDown is the client-side 502 when nothing answers on the local target.
func LocalDown(w http.ResponseWriter, target string) {
	Write(w, http.StatusBadGateway, "local_down", "Local app not responding",
		"nothing listening on <code>"+html.EscapeString(target)+"</code>. Start your app and try again.")
}

// Busy is the 503 when a tunnel has too many requests in flight.
func Busy(w http.ResponseWriter) {
	Write(w, http.StatusServiceUnavailable, "busy", "Tunnel busy",
		"This tunnel has too many requests in flight. Try again in a moment.")
}
