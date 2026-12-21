# Run cardo-flash with Docker Compose

This folder runs cardo-flash on one Linux host with Docker. Two containers:

- **cardo-flash**, the server: the pages, each person's private page, the telemetry endpoints
  and the enroll links. Its data lives in one Docker volume.
- **Caddy** in front: HTTPS for everything, plus `/releases/`, the files a developer's machine
  downloads once while it enrolls.

Everything is built from this checkout on your host. The build pulls the Go, Alpine and Caddy
base images and the Go modules listed in `go.sum`. After that, developer machines download only
from your host and send telemetry only to it.

No Docker? [docs/ADMIN.md](../docs/ADMIN.md) installs the same binary as a `systemd` service.

## Before you start: who holds what

The data volume holds three things that matter:

| File | What it is | Who can use it for what |
|---|---|---|
| `salt` | 32 random bytes that turn each email into a code | With the database, anyone holding it can find out who a code is: hash an address they know, for example `dev@example.com`, and look for the result |
| `config.json` | the admin token and the ingest token | The admin token opens every admin page and Settings. The ingest token only sends data in |
| `cardo-flash.db` | the SQLite database | Counts per code: sessions, cost, tools, artifacts. No prompts, code or file paths |

So whoever can read this host's files or run `docker` on it can link codes to people. Give that
access to the people your organization would trust with it, such as the team that already runs
your internal services, and not to the managers of the people being measured.

The admin, the person who records rollouts and reads the numbers, needs the admin token and a
browser. They do not need access to the host.

Back up the volume (see [Back up](#back-up)) and keep the backups as private as the host. Losing
the salt breaks every code: the same person comes back as someone new.

## What you need

- A Linux host with Docker Engine and the Compose plugin.
- A DNS name for it that developer machines can reach. This guide uses `cardo.example.com`.
- Port 443 open to the developer machines, and port 80 for the redirect to HTTPS.

## 1. Configure

```sh
cd deploy
cp .env.example .env
```

In `.env`, set `CARDO_FLASH_HOST` to your DNS name. The admin page, the enroll links and the
address developer machines send telemetry to all become `https://<that name>`.

Then pick how Caddy gets its certificate:

1. **Let's Encrypt.** The name is in public DNS and ports 80 and 443 are reachable from the
   internet. Leave `CARDO_FLASH_TLS`, `CARDO_FLASH_SITE` and `CARDO_FLASH_TRUSTED_PROXIES` empty.
   Caddy gets the certificate and renews it.
2. **Your organization's certificate.** For a name only your network knows, such as
   `cardo.corp.example.com`. Put the certificate with its chain in `deploy/certs/cert.pem` and
   the key in `deploy/certs/key.pem` (git ignores that folder), then set
   `CARDO_FLASH_TLS=tls /certs/cert.pem /certs/key.pem`. Developer machines must trust the
   authority that signed it, because the enroll script downloads over HTTPS and checks it.
3. **Your own proxy or load balancer handles HTTPS.** Set `CARDO_FLASH_SITE=:80` and
   `CARDO_FLASH_TRUSTED_PROXIES=private_ranges`, point the proxy at port 80 of this host, and have
   it pass every path through, `/releases/` included, with `X-Forwarded-Proto: https`. If the
   proxy's address is not in a private range, put its range instead, for example `203.0.113.0/24`.

## 2. Build and create the data

```sh
docker compose build
docker compose run --rm cardo-flash init
```

The build compiles the release for macOS and Linux on Intel and ARM, so the first one takes a few
minutes. `init` creates the salt, the server id and the tokens in the volume, and prints:

```text
data_dir: /data
server_id: <32 hex characters>
page_url: https://cardo.example.com/
admin_token: <64 hex characters>
```

Keep the admin token in a password manager. Developers enroll with one-time invites instead
(step 4). Running `init` again changes nothing and prints the same values.

## 3. Start

```sh
docker compose up -d
curl -fsS https://cardo.example.com/healthz
```

`/healthz` writes, reads and deletes a row before it answers `{"ok":true,...}`. Then open
`https://cardo.example.com/login` in a browser and paste the admin token into the form. The token
becomes a login cookie; it never goes into an address.

## 4. Invite developers

In **Settings → Developers**, create a one-time invite for each developer and send them the link.
[docs/DEVELOPER.md](../docs/DEVELOPER.md) is the page to send with it: what the enroll command
changes on their machine, and how to remove it.

## What answers where

| Path | Answered by | What it is |
|---|---|---|
| `/releases/` | Caddy | the release built from this checkout: four archives, their checksums, `install.sh` and `VERSION` |
| everything else | cardo-flash | the pages, `/me`, `/v1/*` for telemetry, `/enroll.sh`, `/install.sh`, `/healthz`, `/mcp` |

Caddy keeps no access log unless you add a `log` directive to the `Caddyfile`. If you add one,
know that a developer machine's telemetry URL carries the ingest token and an enroll link carries
an invite, both in the query string.

## Upgrade

Bring the new version into your checkout, set `CARDO_FLASH_VERSION` in `.env` to it, and rebuild:

```sh
docker compose up -d --build
```

The volume keeps the database, the salt and the tokens. Developer machines need nothing: after
enrollment they run no cardo-flash program, only Claude Code sending to your host.

## Back up

Stop the server, copy the volume, start it again:

```sh
docker compose stop cardo-flash
docker run --rm -v cardo-flash_data:/data:ro -v "$PWD":/backup alpine \
  tar -czf /backup/cardo-flash-$(date +%F).tgz -C /data .
docker compose start cardo-flash
```

The archive holds the salt and the tokens, so keep it as private as the host. To restore it on a
fresh host, create the containers and the empty volume without starting them, unpack, then start:

```sh
docker compose create
docker run --rm -v cardo-flash_data:/data -v "$PWD":/backup alpine \
  tar -xzf /backup/cardo-flash-2026-01-31.tgz -C /data
docker compose up -d
```

## Demo data

To look at the screens before real data arrives, generate the invented Acme organization:

```sh
docker compose exec cardo-flash cardo-flash demo seed --scenario acme
docker compose restart cardo-flash
```

It takes a few minutes and writes `demo-acme.db` beside the real database. Pick **Invented data · Acme**
in the admin header to see it. It never receives telemetry. To remove it, run
`docker compose exec cardo-flash cardo-flash demo wipe --scenario acme` and restart.
[docs/DEMO-DATA.md](../docs/DEMO-DATA.md) describes the organization and its stories.

## Remove

```sh
docker compose down       # stops both containers; the data stays in the volume
docker compose down -v    # also deletes the volume: database, salt and tokens, with no undo
```

Developers take the settings off their machines with the remove command in
[docs/DEVELOPER.md](../docs/DEVELOPER.md).
