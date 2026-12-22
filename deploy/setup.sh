#!/bin/sh
# One-time setup: start headscale and store an API key for duskshine-server in .env.
set -e
cd "$(dirname "$0")"
touch .env
grep -q '^HEADSCALE_API_KEY=' .env && { echo ".env already has an API key"; exit 0; }
HEADSCALE_API_KEY=x docker compose up -d headscale
sleep 3
key=$(HEADSCALE_API_KEY=x docker compose exec -T headscale headscale apikeys create --expiration 87600h)
echo "HEADSCALE_API_KEY=$key" >> .env
chmod 600 .env
echo "done: now set PUBLIC_URL (your https URL) in .env, then docker compose up -d"
