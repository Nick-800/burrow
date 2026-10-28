# Deploying the burrow server

You need a small Linux VPS with a public IP and a domain you control. These
examples use `burrow.example.com`: tunnels will live at
`<name>.burrow.example.com`.

There are two ways to run it:

| | Shape A: burrow on 443 | Shape B: behind nginx or Caddy |
|---|---|---|
| Good when | the box does nothing else | the box already runs a web server |
| TLS | burrow gets a certificate per name, on demand (Let's Encrypt, HTTP-01) | the proxy holds one wildcard certificate (DNS-01) |
| DNS provider API needed | no | yes, for the wildcard certificate |
| First request to a new name | waits a few seconds for its certificate | instant |

## 1. DNS (both shapes)

Create two records pointing at the server:

```
burrow.example.com      A     203.0.113.10
*.burrow.example.com    A     203.0.113.10
```

Add `AAAA` records too if the server has IPv6. Check them with
`dig +short anything.burrow.example.com`.

## 2. Install the binary and a token

```sh
# on the server
sudo install -m 0755 burrow /usr/local/bin/burrow
burrow token new                       # prints a token; keep it for step 5
sudo install -D -m 0600 deploy/server.example.toml /etc/burrow/server.toml
sudoedit /etc/burrow/server.toml       # domain, tokens, and the shape you chose
```

## 3a. Shape A: burrow on ports 80 and 443

In `/etc/burrow/server.toml`:

```toml
domain = "burrow.example.com"
tokens = ["…"]
tls = "auto"
acme_email = "you@example.com"
```

Open the firewall for both ports. Port 80 answers Let's Encrypt's HTTP-01
challenges and redirects everything else to https.

```sh
sudo ufw allow 80/tcp && sudo ufw allow 443/tcp
```

Burrow only asks for a certificate for the apex and for names that have a
tunnel right now, so strangers can't make it request certificates for
random names.

**Let's Encrypt limits.** Every new name needs its own certificate, and Let's
Encrypt issues at most 50 certificates per registered domain per week. Burrow
reuses the random name each local port had last time, which keeps the count
low. If you churn through many names, use Shape B (one wildcard certificate).
While testing, set
`acme_ca = "https://acme-staging-v02.api.letsencrypt.org/directory"` to use
the staging CA, then delete `/var/lib/burrow/certs` before switching to
production.

## 3b. Shape B: behind nginx or Caddy

Burrow speaks plain HTTP on localhost and the proxy terminates TLS:

```toml
domain = "burrow.example.com"
tokens = ["…"]
tls = "off"
listen = "127.0.0.1:8080"
public_url = "https://burrow.example.com"
trusted_proxies = ["127.0.0.1/32", "::1/128"]
```

`public_url` makes the URLs burrow hands out say `https://`.
`trusted_proxies` lets burrow believe the proxy's `X-Forwarded-For` and
`X-Forwarded-Proto` headers. Burrow uses them for the login rate limit and
passes them on to your app. From any other address those headers are
replaced, so visitors can't spoof them.

The proxy needs a **wildcard certificate**, which Let's Encrypt only issues
through DNS-01 challenges, so it needs API access to your DNS provider.

- **nginx**: [`deploy/nginx/burrow.conf`](../deploy/nginx/burrow.conf). Get the
  certificate with certbot and your provider's DNS plugin, e.g.
  `certbot certonly --dns-cloudflare --dns-cloudflare-credentials /root/cf.ini -d burrow.example.com -d '*.burrow.example.com'`.
  The config passes `Upgrade`/`Connection` through (burrow's own connection
  and WebSockets both need them), turns off buffering for streaming
  responses, and keeps long-lived connections open for an hour.
- **Caddy**: [`deploy/caddy/Caddyfile`](../deploy/caddy/Caddyfile). Build Caddy
  with your DNS module (`xcaddy build --with github.com/caddy-dns/cloudflare`).
  Caddy passes upgrades and `X-Forwarded-*` through on its own.

Only 80 and 443 need to be open; 8080 stays on localhost.

## 4. Run it with systemd

```sh
sudo cp deploy/burrow.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now burrow
journalctl -u burrow -f
```

The unit runs burrow as a throwaway user (`DynamicUser=yes`), passes it
`/etc/burrow/server.toml` through `LoadCredential` (so the file can stay
root-only), keeps certificates in `/var/lib/burrow`, and grants only `CAP_NET_BIND_SERVICE` so
Shape A can bind 80 and 443 without root. On `systemctl stop`/`restart`,
burrow finishes in-flight requests and tells clients to reconnect. They come
back on their own, with the same URLs.

## 5. Connect from your laptop

```sh
burrow login --server https://burrow.example.com --token <token>
burrow http 3000
```

`burrow login` checks the token without claiming a tunnel and saves both to
`~/.config/burrow/config.toml` (mode 0600).

## First-deploy checklist

- [ ] `dig +short burrow.example.com` and `dig +short test.burrow.example.com` both return the server's IP.
- [ ] Ports 80 and 443 are open in the VPS provider's firewall *and* in `ufw`/`nftables`.
- [ ] `/etc/burrow/server.toml` has the real domain and at least one token, and is mode 0600 (root only).
- [ ] Shape A: tried with the staging CA first, then deleted `/var/lib/burrow/certs` and switched to production.
- [ ] Shape B: `nginx -t` (or `caddy validate`) passes, the wildcard certificate covers `*.burrow.example.com`, and `trusted_proxies` matches the proxy's address.
- [ ] `systemctl status burrow` is active and the journal shows `burrow server listening`.
- [ ] `curl https://burrow.example.com/_burrow/health` prints `ok`.
- [ ] `burrow login …` says the token works.
- [ ] `burrow http 3000` prints a URL, and opening it from your phone (off Wi-Fi) shows your app.
- [ ] `sudo systemctl restart burrow` while the client runs: it reconnects with the same URL.

## Troubleshooting

| Symptom | Cause |
|---|---|
| Client: `server answered 400 Bad Request instead of upgrading (is a proxy dropping the Upgrade header?)` | The proxy isn't passing `Upgrade`/`Connection`. In nginx, check `proxy_http_version 1.1` and the two `proxy_set_header` lines with the `map`. |
| Client: `server answered 502 Bad Gateway … is the burrow server running behind it?` | The proxy is up but can't reach burrow: check `systemctl status burrow` and that `listen` matches the proxy's upstream. |
| Client: `server answered 404 Not Found … is --server pointing at a burrow server?` | `--server` points at some other site, or the proxy routes the apex elsewhere. |
| Client: `rate_limited` | Five wrong tokens from your IP in a minute. Wait a minute and check the token. Behind a proxy, make sure `trusted_proxies` is set, or every visitor shares the proxy's IP. |
| Browser: certificate error on a new name (Shape A) | Issuance failed: check `journalctl -u burrow` and that port 80 is reachable from the internet. Let's Encrypt may also be rate-limiting you (see above). |
| Browser: "No tunnel here" | No client is connected with that name. Names are case-insensitive; check the URL the client printed. |
| Server-sent events or streaming arrive all at once | A proxy is buffering. nginx needs `proxy_buffering off` (in the example config). |
| Client: `reconnecting` after the laptop sleeps or changes network | Expected. It notices the dead connection within about a minute and comes back with the same URL; the public URL answers 502 "reconnecting" meanwhile. |
