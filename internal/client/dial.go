package client

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Nick-800/burrow/internal/protocol"
)

const handshakeTimeout = 10 * time.Second

type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (c bufConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// dial connects to the server and performs the HTTP upgrade. connectTo, if
// set, is dialed instead of the server URL's host (the Host header and TLS
// server name still come from the URL).
func dial(ctx context.Context, server *url.URL, connectTo string) (net.Conn, error) {
	host := server.Hostname()
	addr := connectTo
	if addr == "" {
		port := server.Port()
		if port == "" {
			port = map[string]string{"http": "80", "https": "443"}[server.Scheme]
		}
		addr = net.JoinHostPort(host, port)
	}
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()

	var conn net.Conn
	var err error
	if server.Scheme == "https" {
		d := &tls.Dialer{Config: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}}
		conn, err = d.DialContext(ctx, "tcp", addr)
	} else {
		var d net.Dialer
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", addr, err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}

	req := "GET " + protocol.ConnectPath + " HTTP/1.1\r\n" +
		"Host: " + server.Host + "\r\n" +
		"Connection: Upgrade\r\n" +
		"Upgrade: " + protocol.UpgradeToken + "\r\n" +
		"User-Agent: burrow\r\n\r\n"
	if _, err := io.WriteString(conn, req); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("send upgrade: %w", err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("read upgrade response: %w", err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		_ = conn.Close()
		return nil, upgradeError(resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	_ = conn.SetDeadline(time.Time{})
	return bufConn{conn, br}, nil
}

// upgradeError explains a non-101 answer to the connect request on one line,
// with a hint for the usual causes.
func upgradeError(status int, contentType string, body []byte) error {
	hint := ""
	switch status {
	case http.StatusBadRequest:
		hint = " (is a proxy dropping the Upgrade header?)"
	case http.StatusNotFound:
		hint = " (nothing at " + protocol.ConnectPath + ": is --server pointing at a burrow server?)"
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		hint = " (a proxy answered: is the burrow server running behind it?)"
	}
	msg := fmt.Sprintf("server answered %d %s instead of upgrading%s", status, http.StatusText(status), hint)
	if detail := bodySummary(contentType, body); detail != "" {
		msg += ": " + detail
	}
	return errors.New(msg)
}

var htmlTitle = regexp.MustCompile(`(?is)<title>(.*?)</title>`)

// bodySummary is a short one-line version of an error body; HTML pages are
// reduced to their <title>, and dropped if that just repeats the status.
func bodySummary(contentType string, body []byte) string {
	s := string(body)
	if strings.Contains(contentType, "html") || strings.HasPrefix(strings.TrimSpace(s), "<") {
		m := htmlTitle.FindStringSubmatch(s)
		if m == nil {
			return ""
		}
		s = m[1]
	}
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120]) + "…"
	}
	return s
}
