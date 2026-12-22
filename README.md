<div align="center">

<img src="cmd/duskshine-server/static/icon.svg" width="72" alt="">

# duskshine

Use your PC from anywhere. Free, open source remote desktop and game streaming.

[Website](https://ds.5maple.com) · [Download](https://github.com/maplehugs/duskshine/releases/latest)

<img src="cmd/duskshine-server/static/computers.webp" width="760" alt="The duskshine app showing a list of computers">

</div>

## Download

- [Windows](https://github.com/maplehugs/duskshine/releases/latest/download/duskshine-portable-win64.zip)
- [Linux](https://github.com/maplehugs/duskshine/releases/latest/download/duskshine-linux-x64.tar.gz) (needs WebKitGTK 4.1)
- [Android](https://github.com/maplehugs/duskshine-android) ([apk](https://github.com/maplehugs/duskshine/releases/latest/download/duskshine-android.apk), connect only)

Everything is included. It's an early alpha, so expect rough edges.

## Use it

1. Create an account at [ds.5maple.com](https://ds.5maple.com).
2. Open duskshine on both computers and sign in.
3. Turn on **Hosting** on the one you want to reach, and press **Connect** on the other.

`Ctrl+Alt+Shift+Q` ends the session.

## How it works

duskshine runs [Sunshine](https://github.com/LizardByte/Sunshine) and
[Moonlight](https://github.com/moonlight-stream) for you and links your devices
with an encrypted peer-to-peer network. There are no ports to open. You can also
[run your own server](docs/self-hosting.md).

Want to help? See [CONTRIBUTING.md](CONTRIBUTING.md).

## Code signing policy

Windows builds aren't signed yet, so an antivirus may warn about them. We have
applied for free code signing provided by [SignPath.io](https://about.signpath.io),
certificate by [SignPath Foundation](https://signpath.org). Releases are built
from this repository by [GitHub Actions](.github/workflows/release.yml).
Committer, reviewer and approver: [maplehugs](https://github.com/maplehugs).

## Privacy policy

No telemetry, and the server doesn't see your stream. [Details](docs/privacy.md).

## License

[GPL-3.0](LICENSE). Not affiliated with Sunshine, Moonlight or Parsec.
