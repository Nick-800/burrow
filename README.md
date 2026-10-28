<p align="center">
  <img src="assets/logo.png" alt="burrow" width="184">
</p>

<h1 align="center">burrow</h1>

<p align="center">
  Self-hosted tunnels with a live request inspector in your terminal.
</p>

---

Run the server on your own VPS, run `burrow http 3000` on your laptop, and
your local app gets a public HTTPS URL. Every request that comes through
shows up in a terminal inspector, where you can replay it, edit and resend
it, or copy it as curl. No account and no third party: your traffic only
goes through your own server.

> A demo GIF is coming: it's scripted in [demo.tape](demo.tape) and will be
> recorded with [VHS](https://github.com/charmbracelet/vhs).

## Features

- **One binary**, `burrow server` on the VPS and `burrow http PORT` on your laptop.
- **Live inspector**: method, path, status and timing as requests arrive; headers and bodies with JSON, forms and gzip pretty-printed.
- **Replay** a request, **edit it in `$EDITOR`** and resend, or **copy it as curl**.
- **Stable URLs**: each local port gets the same random name next time, and reconnects after sleep, network changes or server restarts keep the URL.
- **Streaming works**: server-sent events, long polls, large uploads and WebSockets go straight through.
- **Automatic HTTPS** with on-demand Let's Encrypt certificates, or run it behind nginx or Caddy.
- **Small and boring to run**: one multiplexed connection per client (yamux), a systemd unit, token auth, rate-limited logins.

## Install

```sh
go install github.com/Nick-800/burrow/cmd/burrow@latest
```

Or download a binary for Linux, macOS or Windows from the
[releases page](https://github.com/Nick-800/burrow/releases).

## Try it locally

`*.localhost` names resolve to your own machine, so you can try the whole
thing without a server:

```sh
burrow server --domain burrow.localhost --token dev           # terminal 1
python3 -m http.server 3000                                   # terminal 2, or any app
burrow http 3000 --server http://burrow.localhost:8080 --token dev   # terminal 3
```

Open the URL it prints (something like
`http://swift-walrus-86.burrow.localhost:8080`) and watch the requests show
up.

## Use it for real

1. Point `burrow.example.com` and `*.burrow.example.com` at a VPS.
2. Run `burrow server` there. [docs/deploy.md](docs/deploy.md) covers both
   setups (burrow on port 443, or behind nginx/Caddy), the systemd unit, and
   a first-deploy checklist.
3. On your laptop:

```sh
burrow login --server https://burrow.example.com --token <token>
burrow http 3000                     # random name, kept for this port
burrow http 3000 --subdomain myapp   # https://myapp.burrow.example.com
```

Make a token with `burrow token new` and add it to the server's `tokens`.

## The inspector

| Key | In the list | In a request |
|---|---|---|
| `j` / `k`, `↓` / `↑` | move | scroll |
| `g` / `G` | newest / oldest | top / bottom |
| `enter` | open the request | |
| `tab`, `h` / `l` | | switch Request / Response |
| `space` / `b` | | page down / up |
| `r` | replay | replay |
| `e` | edit in `$EDITOR`, then send | edit, then send |
| `c` | copy as curl | copy as curl |
| `/` | filter: `POST`, `500`, `4xx`, `/api` (terms combine; `esc` while typing clears it) | |
| `p` | pause the list (new requests are counted) | |
| `esc` | | back to the list |
| `q` | quit | quit |

Replays are marked `↻` and point at the request they came from. The
inspector keeps the latest 500 requests and up to 1 MiB of each body; bigger
bodies still go through untouched and are marked as truncated.

Not in a terminal, or want logs? `--no-tui` prints one line per request and
`--json` prints one JSON object per request.

## `burrow http` flags

| Flag | |
|---|---|
| `--subdomain NAME` | ask for a specific name instead of a random one |
| `--new-name` | don't reuse the random name this port had last time |
| `--host HOST` | the app listens on another host (default `127.0.0.1`) |
| `--host-header rewrite` | send `Host: 127.0.0.1:PORT` to the app instead of the public host |
| `--server URL`, `--token T` | override the saved login (also `BURROW_SERVER`, `BURROW_TOKEN`) |
| `--no-tui`, `--json` | print requests instead of opening the inspector |

## Configuration

**Client**: `burrow login` writes `~/.config/burrow/config.toml`:

```toml
server = "https://burrow.example.com"
token = "…"
```

Flags beat environment variables, which beat the file. Remembered random
names live in `~/.local/state/burrow/names.toml`.

**Server**: `burrow server --config /etc/burrow/server.toml`. Most keys also
have a flag (`--trusted-proxies`, `--public-url`, …), and a flag wins over the
file. See
[deploy/server.example.toml](deploy/server.example.toml):

| Key | Default | |
|---|---|---|
| `domain` | | tunnels live at `<name>.<domain>` |
| `tokens` | | accepted client tokens |
| `tls` | `off` | `auto` for Let's Encrypt, `off` for plain HTTP |
| `listen` | `:443` / `:8080` | depends on `tls` |
| `http_listen` | `:80` | ACME challenges and redirects (`tls = "auto"`) |
| `public_url` | from `domain` | base of the URLs handed out, e.g. `https://burrow.example.com` behind a proxy |
| `trusted_proxies` | | proxies whose `X-Forwarded-*` headers are believed |
| `cert_dir`, `acme_email`, `acme_ca` | | certificate storage and ACME account |
| `grace` | `60s` | how long a disconnected client keeps its name |
| `max_tunnels_per_token` | `5` | |
| `max_streams_per_tunnel` | `100` | concurrent requests before `503 busy` |
| `log_format` | `text` | or `json` |

## How it works

The client opens one connection to the server (`Upgrade: burrow/1`) and
multiplexes it with [yamux](https://github.com/hashicorp/yamux). The first
stream carries a small JSON control protocol (hello, welcome, pings). For
every public request, the server opens a new stream and sends plain HTTP/1.1
down it; the client proxies it to your app through the inspector. If the
connection drops, the server holds the name for a minute while the client
reconnects with backoff.

## Building

```sh
make build   # bin/burrow
make check   # vet, race tests, golangci-lint
```

To record the demo GIF, install [VHS](https://github.com/charmbracelet/vhs)
and run `vhs demo.tape` (it writes `assets/demo.gif`).

## License

MIT, see [LICENSE](LICENSE).
