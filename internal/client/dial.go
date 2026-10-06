package client

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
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
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		_ = resp.Body.Close()
		_ = conn.Close()
		return nil, fmt.Errorf("server answered %s instead of upgrading (is a proxy dropping the Upgrade header?): %s",
			resp.Status, strings.TrimSpace(string(body)))
	}
	_ = conn.SetDeadline(time.Time{})
	return bufConn{conn, br}, nil
}
