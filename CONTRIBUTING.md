# Contributing

Bug reports, translations and pull requests are welcome. For anything larger than
a fix, open an issue first so we can agree on the approach.

## Layout

| Path | What it is |
| --- | --- |
| `core/` | The mesh node, port forwarding, and running Sunshine and Moonlight. Shared by every app. |
| `cmd/duskshine-app/` | Desktop app ([Wails](https://wails.io)). The UI is plain HTML, CSS and JS in `ui/`, with no build step. |
| `cmd/duskshine/` | CLI. |
| `cmd/duskshine-server/` | Accounts, web portal and proxy to headscale. |
| `mobile/` | What the [Android app](https://github.com/maplehugs/duskshine-android) calls, through gomobile. |
| `deploy/` | Docker Compose setup for the server. |

## Build

You need the Go version in [go.mod](go.mod). When you run a build, duskshine uses the
Sunshine and Moonlight in `sunshine/` and `moonlight/` next to it, or the ones
installed on the system.

```sh
go build ./cmd/duskshine            # CLI
go build ./cmd/duskshine-server     # server

# desktop app on Linux, needs the GTK 3 and WebKitGTK 4.1 headers
go build -tags desktop,production,webkit2_41 ./cmd/duskshine-app

# desktop app for Windows, from any OS
GOOS=windows CGO_ENABLED=0 go build -tags desktop,production -ldflags "-H windowsgui" ./cmd/duskshine-app
```

## Test

```sh
go vet ./...
go test ./...
```

`core/mesh_test.go` starts a throwaway control server and streams through a real
mesh in-process, so no server or Sunshine is needed. On Linux the app package
needs the GTK 3 and WebKitGTK 4.1 headers.

To run the server without headscale, enough to see the web pages:

```sh
HEADSCALE_API_KEY=x DUSKSHINE_DB=/tmp/ds/users.json LISTEN=127.0.0.1:8099 go run ./cmd/duskshine-server
```

Two environment variables help when testing on one computer:
`DUSKSHINE_DIR` keeps a second identity in another folder, and `DUSKSHINE_PORT`
gives a second host its own base port.

## Translations

The text in the code is English. Spanish lives in `cmd/duskshine-app/ui/es.js` and
`cmd/duskshine-server/lang.go`. When you add or change text, update both; the
tests fail if a translation is missing or unused.

To add a language to the app, copy `es.js`, load it in `index.html`, and add it to
`langs` and to the language list in `app.js`.

## Style

- Run `gofmt`. Prefer the standard library over a new dependency.
- Fix the cause, not the symptom, and leave a test for logic that can break.
- By contributing you agree that your work is licensed under GPL-3.0.
