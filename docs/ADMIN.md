# Admin guide

This guide is for the person who owns the Cardo Flash server. For a plain-language HTML version with screenshots, open [`site/admin-install.html`](site/admin-install.html). It covers the same install, login and first checks without assuming a coding background.

There are two ways to run the server, both on Linux. [Docker Compose](../deploy/README.md) builds everything on one Docker host and puts HTTPS in front; read it for who should hold the salt and the admin token. This guide installs the binary as a `systemd` service instead. Either way the admin's laptop is only a browser, and developer machines can be macOS or Linux.

It covers a first install, the first login, the settings that matter, and the jobs you will repeat: upgrades, backups and uninstalls.

## What the server is

Cardo Flash is one Go binary and one SQLite database. It serves:

- the admin screens and the private `/me` page;
- `POST /v1/hooks`, `POST /v1/logs` and `POST /v1/metrics` for Claude Code;
- `GET /install.sh` for installs and upgrades;
- `GET /enroll.sh?i=<invite>` for one-time developer enrollment;
- `/healthz`, which writes, reads and deletes a row before answering `ok`.

The data directory holds:

```text
config.json    bind, port, server_id, admin token, ingest token
salt           32 random bytes, used to hash every identity
cardo-flash.db SQLite
...-wal/-shm   SQLite write-ahead log while the service runs
```

and, once someone makes them:

```text
export.db         a full copy of the database from Settings › Export, GitHub token included;
                  move it somewhere safe and delete it here
demo.db           counts from `cardo-flash import`: one person's own transcripts, run by hand
demo-<name>.db    invented demo data from `cardo-flash demo seed`
```

Retention trims `cardo-flash.db` only. The other databases keep what they hold until you delete them.

`config.json` and `salt` are secrets. Keep the directory at `0700` and never copy the database without the salt: old pseudonyms cannot be recovered without it.

## Before you install

These are the limits of this version. Weigh them before you trust the server with your developers' data. Each comes with an example and what to do about it.

1. **Anyone who can read the server's files can pick out one person.** A person's code is the SHA-256 of the salt and their email. Someone who has the `salt` file and the database can hash `sam@example.com` and find Sam's sessions, spend and failed calls. The admin screens never show a person, but the files allow it. With the GitHub sync on, the database alone is enough for anyone who can read your repositories: each stored commit keeps its id, repository and time beside the author's pseudonym. Looking one up on GitHub names the person behind every row with that pseudonym. On the server, `cardo-flash import --email` hashes any address it is given with the live salt, so anyone who can run it there can work out a person's pseudonym the same way. Give shell access, backups and copies of the data directory only to people you would trust with per-person data.
2. **An invite trusts whatever email is typed into it.** The developer types their email when they enroll, and the server does not check that the address is theirs. If Alex runs an invite and types Sam's address, Alex gets Sam's page, and Sam's own link and `--me` stop working. That includes the admin: whoever can create an invite can use one. Send each invite only to the person it is for, over a channel only they read, and pick an admin who manages none of the people measured. If someone's link stops working when they did not enroll again, give them a new invite: enrolling again moves their page back to them.
3. **Every enrolled machine holds the same ingest token.** It sits in each developer's `~/.claude/settings.json`, in the hook addresses and the telemetry headers. It lets a machine send events, not read anything. Anyone who copies it can send made-up sessions under any email, and the charts will count them. The admin holds it too, and could enroll made-up addresses into a small team and send sessions for them, so that a team with one real person clears the five-person floor. Changing it means a new `ingest_token` in `config.json` and enrolling every machine again.
4. **The GitHub token is stored as plain text in the database.** Settings never shows it after you save it, but anyone who can read the database can. Use a fine-grained token that can only read the repositories you list, with read-only access to contents and pull requests.
5. **Team totals can be subtracted.** A team row needs five active people. That stops one person from showing on their own. It does not stop two views from being compared. Say you upload a team CSV, note a team's numbers, then upload one that moves one person out: the difference is that person's week. The upload's own counts also say whether a given address has enrolled. Change the CSV when teams change, not to look at the difference.
6. **Both installers are a script piped into `sh`.** `install.sh` and `enroll.sh` download the release your organization built and check it against a SHA-256 file from the same place. That catches a broken download, not a release someone changed where it is served. Anyone who can write there can change what every developer machine runs, so guard it like the server. To read a script before it runs, download it first: the [developer guide](DEVELOPER.md#before-you-start) shows how, and the same works for `install.sh`.

7. **A server could answer hooks in ways that change sessions.** Claude Code acts on what some hooks answer. The answers to the slash-command, subagent-start and model-switch hooks can add text Claude reads, and the answer before a compaction can stop it or tell it what to keep. Cardo Flash answers every hook with `{"ok":true}` and nothing else, but a server someone else controls, or a changed release, need not. Enrollment never registers the PermissionRequest hook, whose answer can approve a permission request, deny it or change the tool's input, so no answer from the server can approve a tool call your developers would otherwise have been asked about. Guard the server and the release location as you guard the developer machines.
8. **Weekly totals per person are kept for good.** Raw events are deleted after the retention period: 90 days unless you change it, and 0 keeps them forever. Three weekly tables are not trimmed. For each pseudonym and week they hold its totals (sessions, active days, spend, failed calls, permission wait and the like), the artifacts it used by name, below the floor too, and the repositories it worked in. The enrollment record, with its team and area labels, and the private page's open log stay as well. There is no command yet to erase one person, and `--remove` on a developer machine does not tell the server.
9. **What the admin declares the organization's is counted at any size.** A name that matches the patterns in Settings is the organization's and is always named, whatever its count. A pattern such as `.*` would name every artifact one person made, beside a count of 1. A rollout works the same way: register a guess at someone's personal skill, such as `sam-notes`, as a rollout, and the rollout panel shows "1 of 20 enrolled used it", or 0. Keep the patterns to the prefix your rolled-out artifacts share, such as `^acme-`, and register as rollouts only what the organization rolled out. A pattern is applied as events arrive, and the weekly totals keep the result: a name a too-broad pattern matched for a day stays the organization's in those weeks after you narrow it.
10. **The GitHub sync covers everyone who commits to the repositories you list.** Their commits are stored under a pseudonym of their git email whether or not they enrolled. Tell everyone who commits there, not only the people who enroll.
11. **The agent endpoint shares figures with the model behind the agent.** `/mcp` answers with the same totals as the admin screens. The agent you connect, for example Claude Code, sends those answers to its model provider. Connect only an agent whose provider your organization already trusts with this data. There is no setting that turns `/mcp` off: to keep agents out, give the admin token to none, or block `/mcp` at your proxy.
12. **"Did it help?" draws one dot per person.** The panel draws nothing until five people qualify. Then each dot is one person's own rate before and after, with no name on it. Someone who knows that Sam hits far more failed calls than anyone else can still tell which dot is Sam's. Read the dots as a spread, and do not ask who a dot is.
13. **The organization's own totals show in any week, however few people were active.** A team or area row needs five active people; the numbers for the whole organization do not. In the first week of a rollout, or over a holiday, two people may be all the Overview counts, and with one it is that person's sessions, spend and failed calls. Enroll at least five people before you show the Overview to anyone, and read a quiet week's totals as a few people's.
14. **Some breakdowns show small groups.** These have no five-person floor: spend per model each week, spend per subagent over twelve weeks, the people count in the retry-loop tooltips, sessions by IDE and by effort level, prompts by source, API errors by status, and spend by context size. If Sam is the only one who uses a model or an IDE, its weekly spend or session count is Sam's, and a loop tooltip can say "1 person". The names in them are public or the organization's own; the numbers beside them can still be one person's. An artifact's own page also marks each earlier week one to four people used it as "under 5", without the count, and says the week anyone first used it: for a skill one person wrote, that is when they started using it.

Nothing else leaves your network. The two outbound calls, OpenRouter prices and the GitHub sync, stay off until you turn them on in Settings. The Compose setup's default certificate comes from Let's Encrypt, which needs the server's name in public DNS and ports 80 and 443 open to the internet. For a server only your network should reach, use your organization's certificate instead ([Compose guide](../deploy/README.md)).

## For a works council or a data-protection review

What a reviewer usually asks, answered for this version. Your organization still decides the legal basis, the roles and the notice; this list is the facts they rest on.

- **What is kept per person:** a pseudonym, the team and area labels you upload, when each session started and ended, its model calls and their cost, tool calls with whether they failed, the artifact names loaded, and the weekly totals of those. Commits from the GitHub sync carry the author's pseudonym. No prompt text, code, file path, tool input or email address is stored.
- **Where:** one SQLite file and a salt on one server you run, plus a full copy whenever someone exports it and a `demo.db` when someone runs `cardo-flash import` (see the data directory above). Nothing is sent to the authors of Cardo Flash.
- **Who sees what:** the admin sees totals for teams and areas with five people or more, for the whole organization in any week (limit 13), and a few counts below five people: what the admin declares the organization's (limit 9) and the breakdowns in limit 14. Each person sees their own page through their link. Anyone with the server's files can see more: limits 1 and 2 above.
- **How long:** raw events for the retention period (90 days by default); the weekly per-person tables, enrollments and the private page's open log for good (limit 8).
- **Erasure:** no command yet. Removing a machine stops new data; it does not delete old data.
- **What to tell people before they enroll:** to enroll with the email they sign in to Claude Code with, that it is hashed once at enrollment and not stored, what their own page shows, that the hooks send each tool's input when a tool call is denied and the whole line when a prompt starts with a slash command, all of which the server drops on arrival, and who the admin is.

## Install as a `systemd` service

### Build the release

There is no shared release host: you build the release and serve it yourself. On a workstation with Go:

```sh
make release VERSION=0.2.0 BASE_URL=https://releases.example.com/cardo-flash
```

`dist/` then holds four archives (macOS and Linux, Intel and ARM), their SHA-256 checksums, `install.sh` and `VERSION`. Upload all of it to `BASE_URL` on any web server the Linux server and the developer machines can reach. The files must sit at the root of that URL, not in a subdirectory: developer machines download from the same place when they enroll.

### Run the installer

On the Linux server, over SSH, run:

```sh
curl -fsSL https://releases.example.com/cardo-flash/install.sh | sh
```

`releases.example.com` stands for the `BASE_URL` you built with. The running server serves its own `/install.sh` for upgrades.

The installer does the rest. It detects the architecture, downloads the release, verifies its SHA-256, installs the binary, creates the data directory, generates the server ID, salt and admin token, installs a `systemd` service, and waits for `/healthz` to pass a real SQLite write and read. It prints the `page` URL, the admin token, the invite hint and the data directory. There is no build, no Docker, no Node, no Python and no separate database on the server.

The default bind is `127.0.0.1`, which is right for trying it on one machine. Developer machines enroll only over `https` (plain `http` only on the same machine), so to let a team in, keep the service on `127.0.0.1` and put a TLS reverse proxy in front of it. The next section covers that step.

The installer is idempotent. Re-run it to upgrade. It keeps the data, the salt, the server id and both tokens. Developer invites live in SQLite and survive upgrades.

### Install output

```text
page:    http://127.0.0.1:8080/login
admin token (shown once; paste it into the login form): <admin-token>
invites: open Settings -> Developers and create a one-time developer invite
data:    /var/lib/cardo-flash
```

Open `page` in a browser and paste the admin token into the form. The token is exchanged for an HttpOnly cookie and you land on `/`. The token never goes into an address, so it stays out of browser history and proxy logs. If the token is lost and was never rotated, read `config.json` on the admin host. A token rotated in Settings is stored in the database and replaces the one in `config.json`; if that one is lost, stop the server, run `sqlite3 cardo-flash.db "DELETE FROM settings WHERE key = 'admin_token'"` in the data directory, and the token in `config.json` works again. Do not paste it into chat, tickets or screenshots.

The **admin token is not the developer enrollment token**. For each developer, open **Settings -> Developers**, enter a label, and create a one-time invite. The invite link is shown once, expires in seven days, can be revoked, and stores only its SHA-256. Rotating the admin token invalidates old login cookies but does not affect existing developers or their invites.

## Expose it to the team

The default bind is `127.0.0.1`, which is the safe choice on a single machine. Developer machines refuse a plain `http://` server on another machine, because the enrollment carries the email and the hooks carry the ingest token. Keep the service on `127.0.0.1` and put it behind a TLS reverse proxy. Caddy is enough (the [Compose guide](../deploy/README.md) sets this up for you):

```caddyfile
cardo.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

When the request arrives through a TLS proxy, the generated enrollment settings use `https` via `X-Forwarded-Proto`, so developers send telemetry to the public URL, not to a private address.

On the server's firewall, allow ports 80 and 443, not 8080. The page becomes `https://cardo.example.com/login`; developers enroll with the matching `https` URL. Set it as the public URL in **Settings -> Server** so invites carry it.

## First login and the admin token

The page at `/` requires the admin token. A browser without it is sent to `/login`, a form with one password field. Posting the token sets `cf_admin` as an HttpOnly cookie and redirects to the dashboard. A token in the address (`/login?t=...`) is not accepted. A curl call can use the same token as a header:

```sh
curl -H "X-Cardo-Token: <admin-token>" http://127.0.0.1:8080/
```

The admin token starts in `config.json` with mode `0600`. Rotating it in Settings stores the new one in the database, in plain text, where it replaces the first; anyone who can read the database can read it. Rotating invalidates old login cookies. It does not invalidate a developer invite; revoke invites individually in **Settings -> Developers**.

## Reading analytics from an agent (MCP)

The server exposes a read-only [Model Context Protocol](https://modelcontextprotocol.io) endpoint at `/mcp` (streamable HTTP). It is behind the same admin token as the dashboard. The MCP tools only read, but the token is the whole admin login: whoever holds it can also open every admin screen, change settings, upload team lists and create invites through the web pages. Give it only to people and agents you would make admin.

Add it to Claude Code:

```sh
claude mcp add --transport http cardo-flash https://HOST/mcp --header "Authorization: Bearer $TOKEN"
```

For a local install without a proxy, use `http://127.0.0.1:8080/mcp`. After rotating the admin token in Settings, update the header (`claude mcp remove cardo-flash` and add it again).

Tools, all with an optional `week` (ISO label such as `2026-W45`; the current week when omitted):

| Tool | Returns |
|---|---|
| `overview` | the eight headline numbers with volumes and 12-week trends, insights, top artifacts, what changed, data health |
| `measure` | one measure's 12-week series, reading and breakdown (`key`: `active`, `sessions`, `spend`, `commits`, `prs`, `cpc`, `failed`, `loops`) |
| `spend` | spend and cost per commit, with the per-repository breakdown |
| `workflow` | failed calls / 100 tool calls and loops + compactions / 100 sessions |
| `artifacts_list` | the Artifacts table (`filter`: `ours`, the default, for org and home-grown; `org`, `home`, `third`, `builtin`, `dead`, `all`; `kind`; `search`; `sort`) |
| `artifact_detail` | one artifact's reach, by area, and "Did it help?" with every measure and its main one (`kind`, `name`) |
| `delivery` | per-repository commits, PRs, merge time, revert rate, cost per commit, Claude-assisted share |
| `teams` | people per team (teams below the floor have no row) and roster counts |
| `enrollment_summary` | enrolled, active, no data, removed |
| `rollouts` | the rollout table |
| `settings_get` | non-secret settings; tokens are reported as set/unset only |

Resources: `flash://definitions` (what each number means, generated from the same code as the screens) and `flash://privacy` (the floor in effect).

Every tool reads through the same view builders as the screens and the JSON API, so the floor applies identically: a home-grown artifact below the floor is `other`, a small team has no row, and no tool returns a pseudonym, an email, a prompt or code. Each answer carries typed structured content plus a one-line text summary.

## Settings that change the product

### Design

Under **Settings -> Server -> Design**, choose `Classic` (the default) or `Studio` (an alternative look). The choice is saved on the server as `ui_design` (`classic` or `studio`) and applies to every page, for everyone, including each person's own page. It changes only how pages look: the numbers, charts, pages and privacy rules are the same in both. The change is written to the audit log like other settings changes and takes effect on the next page load.

### Developers

Create one-time invites here. Each invite has a label, is valid for seven days, and is shown exactly once. The raw token is not stored; the database keeps only its hash. A used invite appears as `used`, never with who used it; an expired one as `expired`; an unused one can be revoked.

The link looks like `https://cardo.example.com/enroll.sh?i=<invite>`. Developer machines refuse a plain `http://` address unless the server is on the same machine, so set an `https://` public URL first (the [Compose guide](../deploy/README.md) puts Caddy in front). Send it to one developer. A spent invite cannot enroll another machine; it gets the same script as the link without an invite, which only runs `--me` and `--remove` on a machine that already enrolled.

**Permission prompts.** Enrollment does not register Claude Code's PermissionRequest hook. Claude Code acts on that hook's answer, which can approve a permission prompt for the developer, deny it or change the tool's input, and anyone who took over the server, or changed the release it serves, could send such an answer. The Workflow page counts the prompts a person answered from Claude Code's own telemetry instead (a tool decision a person made), and the tool calls a person or a rule denied. How long people waited on a prompt is not measured, so the Permission wait chart says so. A machine enrolled by a release that registered the hook keeps it until it enrolls again (a new invite) or runs `--remove`.

### Teams

Upload an `email,team` or `email,team,area` CSV in Settings. Each address is hashed with the same salt on arrival, matched to an enrollment and dropped. Settings then shows how many people each team has, never who: there is no list of people or codes to edit or read.

A team row appears only when at least five people are active in the week. Below five, the team has no row at all. This is deliberate: a "team of one" is a person.

### Artifacts and rollout

The rollout list is how you tell the product what you shipped: artifact name, kind (`skill`, `command`, `instructions`, `mcp`), arrival date, mode and a note. Do not infer a rollout from usage; record it. The product uses the list to separate "we shipped it" from "someone happened to load it".

Artifact names from your organization stay visible when at least five distinct people used one in the week. A home-grown artifact below the floor becomes `other`. Organization artifacts and Claude Code built-ins are exempt from the floor, as described in `SPEC.md`.

### Floor and retention

- Minimum group size defaults to 5. It can be raised, and never set below 5. A raised floor can be set back down to 5, so agree any raise in writing. Raised floors hide more, not less.
- Raw retention defaults to 90 days. Weekly rollups are never deleted. A rollup from day 91 still answers the page.
- Retention deletes raw rows, not rollups. Back up before changing the window if you need the raw history.

### GitHub

The GitHub adapter is for delivery data. Add a token with read access to the repositories you name, then put the repository list in Settings. It reads `api.github.com` only; GitHub Enterprise Server is not supported. It syncs when you click **Sync now**, not on a timer. The token is write-only: the UI shows `set` or `not set`, never the value. The adapter stores:

- commit counts and authors hashed with the salt;
- pull requests, merge time and revert detection by a `Revert ...` title;
- Claude-assisted detection by the co-author trailer.

It does not store PR titles, descriptions, code, file paths, or email addresses. Revert detection is approximate and labelled that way in the UI.

If GitHub is not configured, the OTel counters `claude_code.commit.count` and `claude_code.pull_request.count` still give you commit and PR counts.

### OpenRouter prices

The bundled price table works offline. Turn on OpenRouter sync only if you want current model prices:

- `pricing_source=bundled` is the default;
- `pricing_source=openrouter` makes one request to the public OpenRouter model list when the server starts and when you click **Sync now**;
- a failed sync keeps the previous table and marks it stale;
- an unknown model has `unpriced=1` and renders "unpriced models", never `$0.00`.

The server makes two kinds of outbound call, both off until you turn them on: the GitHub sync, which sends your token and the repository names to `api.github.com`, and the OpenRouter price request, which sends nothing about the organization. If you configure neither, the server contacts no outside host. If the network blocks both, keep the bundled price table and the OTel delivery counters.

### Personal pages

Each person's `/me` page shows their own week against their own past. The enroll command prints its link on the person's machine, once. Nothing in Settings can make, list or open one. Whoever runs the server can still reach a person's page by the two routes in [Before you install](#before-you-install), limits 1 and 2.

If a person loses the link or shares it by mistake, they ask for a new one from the machine they enrolled, and the old one stops opening:

```sh
curl -fsSL https://cardo.example.com/enroll.sh | sh -s -- --me
```

That uses a key the enroll command kept in the person's `~/.cardo-flash/client.json`. The database keeps only the SHA-256 of the link's token and of that key. Enrolling the same person on another machine moves the key there.

## Backups

Stop the service before copying the data directory:

```sh
# Linux, user install
systemctl --user stop cardo-flash

# Linux, root install
systemctl stop cardo-flash

cp -a ~/.cardo-flash ~/cardo-flash-backup-$(date +%F)
# For a root install: cp -a /var/lib/cardo-flash /var/backups/cardo-flash-$(date +%F)
```

Restore the whole directory, not just the database. The salt is part of the identity system.

The service manager and the data directory are the only state outside the directory. If you move the server to another host, install fresh, stop it, copy the directory, and start it again. Do not run two servers against one SQLite file.

## Upgrade

Re-run the installer from the release host or from the running server:

```sh
curl -fsSL https://releases.example.com/cardo-flash/install.sh | sh
# or, for an existing server
curl -fsSL http://127.0.0.1:8080/install.sh | sh
```

The server's `/install.sh` is its embedded copy, with its own release URL. That is the upgrade path when the release host is not reachable but the old binary is still running.

The installer keeps the token and the data. The `systemd` path uses `enable --now`. If the health check fails, read the service log and re-run; the installer is safe to repeat.

## Uninstall

```sh
curl -fsSL http://127.0.0.1:8080/install.sh | sh -s -- --uninstall
```

This stops the service and removes the binary. The data directory remains. Add `--purge` to delete the database, salt and config as well. There is no undo for a purge.

## Troubleshooting

**The page returns 401.** A request without the admin cookie that is not a browser page view (curl, a script) gets 401. Log in at `/login` in a browser, or send the token as `X-Cardo-Token`.

**The installer cannot download the tarball.** Check `BASE_URL`. The files must be at the root of that URL and the `VERSION` file must name the release. `CARDO_FLASH_BASE_URL` overrides the stamped default at install time.

**The service starts but `/healthz` fails.** Read the log with `journalctl -u cardo-flash` for a root install or `journalctl --user -u cardo-flash` for a user install. The usual causes are a read-only data directory, a full disk, or a port already in use.

**The page is reachable but developers cannot enroll.** Check that the invite is still active in **Settings -> Developers** and that the URL uses the public hostname, not `127.0.0.1`. Each invite is one-time and expires after seven days. Check that `/healthz` reports `salt_version`; a server without a salt refuses enrollment.

**I changed the port and the service did not move.** `init` only changes bind and port when you pass them explicitly. Re-run `init --port <new>` or edit `config.json` while the service is stopped, then restart. Do not edit a live config and assume the old process sees it.

**The database is growing.** Raw rows are the largest table. Lower `retention_days` only after a backup; rollups stay. Check `BENCH.md` for the 1M-row numbers.

## What not to do

- Do not add a per-person admin screen. The product's private-page rule is the reason people will install it.
- Do not store prompt text, code, paths or tool parameters to "improve" a chart.
- Do not compare an HTML change with a schema migration through one raw cost number. Use work type and volume, or the comparison is noise.
- Do not put the admin token or an unspent invite in a public page or a screenshot. The admin token opens the dashboard; an invite lets one machine join this server.
