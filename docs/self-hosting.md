# Self-host the server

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
