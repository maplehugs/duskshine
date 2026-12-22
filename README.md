<div align="center">

<img src="cmd/duskshine-server/static/icon.svg" width="72" alt="">

# duskshine

**Your PC, on any screen.**<br>
Open source remote desktop and game streaming. Sign in, pick a computer, connect.

[![CI](https://github.com/maplehugs/duskshine/actions/workflows/ci.yml/badge.svg)](https://github.com/maplehugs/duskshine/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/maplehugs/duskshine?color=e8833a)](https://github.com/maplehugs/duskshine/releases/latest)
[![License: GPL-3.0](https://img.shields.io/badge/license-GPL--3.0-e8833a)](LICENSE)

[Website](https://ds.5maple.com) · [Download](#download) · [Get started](#get-started) · [Self-host](#self-host-the-server) · [Contributing](CONTRIBUTING.md)

<img src="cmd/duskshine-server/static/computers.webp" width="760" alt="The duskshine app showing a list of computers with their latency">

</div>

duskshine puts accounts and a private network around
[Sunshine](https://github.com/LizardByte/Sunshine) and
[Moonlight](https://moonlight-stream.org), so they work like Parsec: your
computers show up in a list and you click one. You don't forward ports, look up
IP addresses, type PINs or install a VPN.

> [!NOTE]
> This is early alpha software. The Windows, Linux and Android apps work, but expect rough edges.

## Features

- **Connect in one click.** Computers pair by themselves the first time.
- **Works through NAT.** Devices connect peer to peer over WireGuard. If a
  network blocks that, traffic goes through an encrypted relay.
- **Moonlight's streaming.** Hardware H.264, HEVC and AV1, HDR, 4:4:4, high
  frame rates, controllers. The options are in the app's settings.
- **Host with one switch.** duskshine runs its own Sunshine next to any you
  already have, and reuses your apps and settings.
- **Pick the monitor** before you connect, and see each computer's latency and
  whether the path is direct.
- **Self-hostable.** The server is one `docker compose up`, with an admin page,
  optional closed sign-up and captcha.
- **No telemetry.** The app is in English and Spanish.

| Pick a monitor | Client settings | Host settings |
| --- | --- | --- |
| ![Menu of a computer with its monitors](cmd/duskshine-server/static/menu.webp) | ![Resolution, fps, bitrate and codec](cmd/duskshine-server/static/settings-client.webp) | ![Hosting, display, encoder and capture](cmd/duskshine-server/static/settings-host.webp) |

## Download

| | Connect | Host | |
| --- | :---: | :---: | --- |
| **Windows** 10/11 | ✓ | ✓ | [duskshine-portable-win64.zip](https://github.com/maplehugs/duskshine/releases/latest/download/duskshine-portable-win64.zip), nothing to install, Moonlight included |
| **Linux** x64 | ✓ | ✓ | [duskshine-linux-x64.tar.gz](https://github.com/maplehugs/duskshine/releases/latest/download/duskshine-linux-x64.tar.gz), needs WebKitGTK 4.1 and `moonlight` |
| **Android** 7+ | ✓ | | [duskshine-android.apk](https://github.com/maplehugs/duskshine/releases/latest/download/duskshine-android.apk), a [Moonlight fork](https://github.com/maplehugs/duskshine-android) |

To host, install [Sunshine](https://github.com/LizardByte/Sunshine/releases/latest) too.

The Windows build isn't signed yet, so SmartScreen or an antivirus may stop it
(see [code signing](#code-signing-policy)). Each release lists SHA-256 checksums.

## Get started

1. Create an account at [ds.5maple.com](https://ds.5maple.com), or on
   [your own server](#self-host-the-server).
2. On the computer you want to reach, install Sunshine, open duskshine, sign in
   and turn on **Hosting**.
3. On another computer or your phone, sign in with the same account and press
   **Connect**.

While streaming, `Ctrl+Alt+Shift+Q` ends the session and `Ctrl+Alt+Shift+S`
shows statistics. These are Moonlight's shortcuts.

### Without a desktop

`duskshine-cli` does the same from a terminal, for servers and scripts:

```sh
duskshine-cli login https://ds.5maple.com you@example.com
duskshine-cli host                # share this computer until Ctrl+C
duskshine-cli list                # your devices
duskshine-cli connect my-pc       # stream one
```

### If something doesn't work

- **The picture is corrupted or stutters.** Lower the bitrate in Settings >
  Client, or set the decoder to Software to rule out a driver problem.
- **It says "Via relay".** One of the networks blocks direct connections. It
  still works, with more latency. UDP must be allowed out.
- **Anything else.** Settings > About opens the log. Please attach it to an
  [issue](https://github.com/maplehugs/duskshine/issues/new/choose), after removing
  anything private.

## How it works

```mermaid
flowchart LR
  subgraph client [Your laptop or phone]
    M[Moonlight] <--> C[duskshine]
  end
  subgraph host [Your PC]
    H[duskshine] <--> S[Sunshine]
  end
  C <== "video, audio, input<br>(WireGuard, peer to peer)" ==> H
  C -. "sign in, find devices" .-> D[duskshine-server<br>accounts + headscale]
  H -. "sign in, find devices" .-> D
```

- **duskshine-server** handles accounts and introduces devices to each other. It
  sits in front of [headscale](https://github.com/juanfont/headscale), an open
  source WireGuard coordination server. Each account is a separate network that
  only reaches its own devices.
- **The app** joins that network in userspace with
  [tsnet](https://pkg.go.dev/tailscale.com/tsnet), so it needs no admin rights
  and no Tailscale install or account.
- **Hosting** starts a private Sunshine that listens only on `127.0.0.1` and is
  reachable only through that network.
- **Connecting** forwards the host's ports to a loopback address and runs
  Moonlight against it. The two apps exchange the pairing PIN for you.

Streams don't pass through the server unless a direct connection fails, and an
open peer-to-peer stream survives the server going down.

## Self-host the server

You need a machine with Docker, a domain, and HTTPS in front.

```sh
git clone https://github.com/maplehugs/duskshine && cd duskshine/deploy
./setup.sh                                   # starts headscale, puts an API key in .env
cat >> .env <<END
PUBLIC_URL=https://ds.example.com
TRUST_PROXY=1
ADMIN_EMAILS=you@example.com
END
docker compose up -d
```

1. Point HTTPS at `127.0.0.1:8000`. With Caddy that is
   `ds.example.com { reverse_proxy 127.0.0.1:8000 }`.
2. Open **UDP 3478**, which devices use to find a direct path.
3. Point the DNS record straight at the server. CDN proxies such as
   Cloudflare's orange cloud break the connection.
4. Sign up with your `ADMIN_EMAILS` address **right away**. Emails aren't
   verified, so until you do, anyone who signs up with it becomes the admin.

`/admin` lets you manage accounts, close public sign-up and set up a captcha
(Turnstile, reCAPTCHA v2 or hCaptcha). In the app, enter your address under
**Server** when you sign in.

To try it locally without HTTPS:
`docker compose -f docker-compose.yml -f docker-compose.dev.yml up -d`.

## Build from source

You need the Go version in [go.mod](go.mod). See [CONTRIBUTING.md](CONTRIBUTING.md)
for the code layout.

```sh
go build ./cmd/duskshine            # CLI
go build ./cmd/duskshine-server     # server

# desktop app on Linux, needs the GTK 3 and WebKitGTK 4.1 headers
go build -tags desktop,production,webkit2_41 ./cmd/duskshine-app

# desktop app for Windows, from any OS
GOOS=windows CGO_ENABLED=0 go build -tags desktop,production -ldflags "-H windowsgui" ./cmd/duskshine-app
```

## Roadmap

- [ ] Signed Windows builds and installers
- [ ] Sunshine bundled on Windows
- [ ] Switch monitors during a stream
- [ ] Email verification and password reset
- [ ] Share a computer with another account
- [ ] macOS

## Code signing policy

Windows and Linux releases are built from this repository by GitHub Actions
([release workflow](.github/workflows/release.yml)). We have applied for free
code signing provided by [SignPath.io](https://about.signpath.io), certificate by
[SignPath Foundation](https://signpath.org). Until that is approved the Windows
executables are unsigned, and some antivirus programs may flag them.

- Committers and reviewers: [maplehugs](https://github.com/maplehugs)
- Approvers: [maplehugs](https://github.com/maplehugs)

Only binaries built from this repository's source are signed. Bundled
third-party programs (Moonlight) stay signed or unsigned as their upstream
publishes them. The Android app is built from
[its own repository](https://github.com/maplehugs/duskshine-android) and is not
covered by this policy.

## Privacy policy

duskshine sends no telemetry. Tailscale's log upload is turned off in the code.

The app only talks to the duskshine server that you pick at sign-in, and to your
own devices. The default is https://ds.5maple.com and you can use your own. The
server stores your email, a bcrypt hash of your password, your device names, a
hash that identifies each device, and the network addresses your devices use to
find each other. If the server has a captcha, its provider sees your visit to the
sign-up and sign-in pages.

The server does not see the stream. Video, audio and input go directly between
your devices, end-to-end encrypted with WireGuard; only if a direct path fails do
they go through the server's encrypted relay. You can remove devices or delete
your account on the server's web page.

The program does not transfer any other information to other networked systems
unless the user or the person operating it specifically asks it to.

## Credits and license

duskshine is [GPL-3.0](LICENSE). It stands on
[Sunshine](https://github.com/LizardByte/Sunshine) and
[Moonlight](https://github.com/moonlight-stream) (GPL-3.0),
[Tailscale](https://github.com/tailscale/tailscale) and
[headscale](https://github.com/juanfont/headscale) (BSD-3-Clause), and
[Wails](https://wails.io) (MIT). It is not affiliated with any of them, or with Parsec.
