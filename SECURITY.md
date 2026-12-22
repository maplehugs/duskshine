# Security

Please don't open a public issue for a vulnerability. Report it privately through
[GitHub's security advisories](https://github.com/maplehugs/duskshine/security/advisories/new).
This is a small project, so expect a first answer within about a week.

Only the latest release gets fixes.

Things worth knowing when you look for problems:

- Accounts must be isolated: a device should never reach another account's devices.
- Sunshine's ports must only be reachable from `127.0.0.1` and through the mesh.
- The host agent (`GET /info`, `POST /pair`, `POST /display` on the mesh) must only
  answer devices of the same account.
- headscale's admin API (`/api/`) must not be reachable through duskshine-server.
- Emails are not verified yet. This is a known gap.
