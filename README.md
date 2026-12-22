# duskshine

Remote desktop and game streaming in the style of Parsec, built on
[Sunshine](https://github.com/LizardByte/Sunshine) and
[Moonlight](https://moonlight-stream.org). You sign in with an email and
password, your machines show up in a list, and you click one to start
streaming. There are no ports to forward, no PINs to type and no
Sunshine web panel to deal with.

> **Status: early alpha.** Linux host and client and the Android client
> work. Windows is a portable client test build. Expect rough edges.

## How it works

- **duskshine-server** handles accounts (sign-up is a web page at the
  server's address) and introduces devices to each other. It runs [headscale](https://github.com/juanfont/headscale), an
  open source WireGuard coordination server, behind an email and
  password login. Every account is an isolated network that can only
  reach its own devices.
- **The app** joins that network through
  [tsnet](https://pkg.go.dev/tailscale.com/tsnet) in userspace, so it
  needs no admin rights and no Tailscale install or account. Devices
  connect **peer to peer** using NAT traversal. Only when that fails
  does traffic go through the server's encrypted relay (DERP).
- **Hosting** starts a private Sunshine bound to `127.0.0.1` (base port
  57989), so it can sit next to a Sunshine you already run. It is
  reachable only through the mesh.
- **Connecting** forwards a host's Sunshine ports to a loopback address
  (`127.x.y.z`) and drives Moonlight against it. For pairing, the
  client picks a PIN and the host agent types it into its own Sunshine.

The server only introduces devices to each other. Video, audio and
input never pass through it unless the relay is needed, and an open
stream keeps working even if the server goes down.

## Use it

Linux (needs `sunshine` to host and `moonlight` to connect):

Create an account on the server's web page (for the public server, open
https://ds.5maple.com). Then:

```sh
duskshine login https://ds.5maple.com you@example.com   # once per device
duskshine host                  # on the machine you want to reach
duskshine connect <device>      # from another machine
duskshine                       # no arguments: guided login + device picker
```

Windows: unzip the portable build and double-click `duskshine.exe`.
Moonlight portable is bundled.

Android: install the APK from
[duskshine-android](https://github.com/maplehugs/duskshine-android), a
Moonlight fork with duskshine built in.

`https://ds.5maple.com` is a free public server. To run your own, see
below.

## Self-host the server

```sh
cd deploy
./setup.sh                                  # starts headscale, creates an API key in .env
echo PUBLIC_URL=https://ds.example.com >> .env
echo TRUST_PROXY=1 >> .env
docker compose up -d
```

Put HTTPS in front of `127.0.0.1:8000`, for example with Caddy:
`ds.example.com { reverse_proxy 127.0.0.1:8000 }`. Also open
**UDP 3478** for the relay's STUN. The DNS record must point straight at
the server; don't put it behind a CDN proxy such as Cloudflare's orange
cloud.

For local development without HTTPS, use
`docker compose -f docker-compose.yml -f docker-compose.dev.yml up -d`.

## Build

```sh
go build ./cmd/duskshine ./cmd/duskshine-server
GOOS=windows CGO_ENABLED=0 go build ./cmd/duskshine
gomobile bind -target android/arm64,android/amd64 -androidapi 24 \
  -javapkg com.maplehugs.duskshine -o duskshine.aar ./mobile   # for the Android app
```

## Not done yet

- A desktop GUI. The client is a CLI plus a guided terminal menu.
- Windows hosting (bundled Sunshine), installers and code signing.
- Email verification and password reset.
- Sharing a machine with another account.

## License

GPL-3.0. Sunshine and Moonlight are GPL-3.0. tsnet and headscale are
BSD-3-Clause.
