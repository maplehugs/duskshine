# duskshine

Remote desktop and game streaming in the style of Parsec, built on
[Sunshine](https://github.com/LizardByte/Sunshine) and
[Moonlight](https://moonlight-stream.org). You sign in with an email and
password, your machines show up in a list, and you click one to start
streaming. There are no ports to forward, no PINs to type and no
Sunshine web panel to deal with.

![The duskshine app: your computers and a Connect button](docs/computers.png)

> **Status: early alpha.** The desktop app (Windows portable, Linux), the
> CLI and the Android client work. Expect rough edges.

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

1. Create an account on the server's web page (the public server is
   https://ds.5maple.com).
2. Open the **duskshine** app and sign in. On the computer you want to
   reach, turn on **Hosting** (it needs [Sunshine](https://github.com/LizardByte/Sunshine)
   installed; it reuses your Sunshine apps and settings).
3. On another computer or your phone, pick that computer and press
   **Connect**. If it has several monitors or apps, choose one on its card.

| Client settings | Host settings |
| --- | --- |
| ![](docs/settings-client.png) | ![](docs/settings-host.png) |

Settings has Moonlight's stream options (resolution, fps, bitrate, codec,
HDR...) and Sunshine's host options (monitor, encoder, capture). Anything
left on "Moonlight" keeps what Moonlight itself is set to.

Downloads: [releases](https://github.com/maplehugs/duskshine/releases).
Windows is portable with Moonlight bundled. Android is
[duskshine-android](https://github.com/maplehugs/duskshine-android), a
Moonlight fork. On Linux the app needs WebKitGTK 4.1, plus `moonlight`
to connect.

There's also a CLI (`duskshine-cli login | host | list | connect | logout`)
for headless hosts.

## Self-host the server

```sh
cd deploy
./setup.sh                                  # starts headscale, creates an API key in .env
echo PUBLIC_URL=https://ds.example.com >> .env
echo TRUST_PROXY=1 >> .env
echo ADMIN_EMAILS=you@example.com >> .env    # these accounts get the admin page
docker compose up -d
```

The server's address shows a landing page with sign-up and login. Admins
get **/admin**: accounts and devices, create or delete accounts, reset
passwords, close public sign-up, and add a captcha (Cloudflare Turnstile,
Google reCAPTCHA v2 or hCaptcha: paste the site key and secret).

Put HTTPS in front of `127.0.0.1:8000`, for example with Caddy:
`ds.example.com { reverse_proxy 127.0.0.1:8000 }`. Also open
**UDP 3478** for the relay's STUN. The DNS record must point straight at
the server; don't put it behind a CDN proxy such as Cloudflare's orange
cloud.

For local development without HTTPS, use
`docker compose -f docker-compose.yml -f docker-compose.dev.yml up -d`.

## Build

```sh
go build ./cmd/duskshine ./cmd/duskshine-server                     # CLI + server
go build -tags desktop,production,webkit2_41 ./cmd/duskshine-app      # desktop app (Linux)
GOOS=windows CGO_ENABLED=0 go build -tags desktop,production \
  -ldflags -H=windowsgui ./cmd/duskshine-app                          # desktop app (Windows)
gomobile bind -target android/arm64,android/amd64 -androidapi 24 \
  -javapkg com.maplehugs.duskshine -o duskshine.aar ./mobile   # for the Android app
```

## Not done yet

- Switching monitor mid-stream from an in-stream overlay (today you pick it before connecting).
- Bundled Sunshine and installers; code signing.
- Email verification and password reset.
- Sharing a machine with another account.

## Code signing policy

Windows releases are built from this repository by GitHub Actions
([release workflow](.github/workflows/release.yml)). We have applied for
free code signing provided by [SignPath.io](https://about.signpath.io),
certificate by [SignPath Foundation](https://signpath.org). Until that is
approved the Windows executables are unsigned, and some antivirus programs
may flag them.

- Committers and reviewers: [maplehugs](https://github.com/maplehugs)
- Approvers: [maplehugs](https://github.com/maplehugs)

Only binaries built from this repository's source are signed. Bundled
third-party programs (Moonlight) stay signed or unsigned as their
upstream publishes them.

## Privacy policy

duskshine sends no telemetry. Tailscale's log upload is turned off in
the code.

The app only talks to the duskshine server that you pick at sign-in, and
to your own devices. The default is https://ds.5maple.com and you can
use your own. The server stores your email, a bcrypt hash of your
password, your device names, and the network addresses your devices use
to find each other. It does not see the stream. Video, audio and input go
directly between your devices, end-to-end encrypted with WireGuard; only
if a direct path fails do they go through the server's encrypted relay.
You can remove devices or your account on the server's web page.

The program does not transfer any other information to other networked
systems unless the user or the person operating it specifically asks it to.

## License

GPL-3.0. Sunshine and Moonlight are GPL-3.0. tsnet and headscale are
BSD-3-Clause.
