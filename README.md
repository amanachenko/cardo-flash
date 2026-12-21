<div align="center">
  <img src="brand/mark.svg" width="84" alt="cardo-flash mark">
  <h1>cardo-flash</h1>
  <p><strong>See which Claude Code skills help.</strong><br>
  Self-hosted measurement for a small engineering team: adoption, spend and whether a rollout helped, in one quiet page.</p>
  <p>
    <a href="docs/site/index.html"><b>Docs</b></a> ·
    <a href="landing/index.html"><b>Landing</b></a> ·
    <a href="docs/screens"><b>Screens</b></a> ·
    <a href="BENCH.md"><b>Benchmark</b></a> ·
    <a href="SPEC.md"><b>Spec</b></a>
  </p>
  <p>
    <img alt="Go 1.26" src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white">
    <img alt="One SQLite file" src="https://img.shields.io/badge/database-one%20SQLite%20file-003B57?logo=sqlite&logoColor=white">
    <img alt="Linux server" src="https://img.shields.io/badge/server-Linux%20%2B%20systemd-0F172A?logo=linux&logoColor=white">
    <img alt="No per-person ranking" src="https://img.shields.io/badge/ranking-none-047857">
  </p>
</div>

![Cardo Flash: see which skills help](docs/og.png)

<p align="center"><sub>One binary. One SQLite file. One page. No prompt or code is stored, and no screen ranks a person.</sub></p>

## Why

A skill ships. People say it feels faster. The invoice goes up. Nobody can show which part of the work changed, or whether the artifact was worth the attention.

Cardo Flash answers one narrow question: **did this shared Claude Code artifact reach the team, and did the team-level outcome move after it arrived?** It is not an employee scoreboard. The admin screens never name a person. The one person-level page belongs to the person holding its private link.

## What you get

| Screen | What it answers |
|---|---|
| **Overview** | Who is active, what the week cost, how many changes shipped, and where the trend is going. |
| **Artifacts** | Which skills, commands, instructions and MCP servers reached people, area by area. A second tab records what the organization rolled out and what it changed, since telemetry never shows a file's text changing. |
| **An artifact's page** | Who uses it, in which areas, and did it help: the same people's sessions with it against their sessions without it, in the same weeks. |
| **Spend, Friction, Timeline** | Where the money goes and which Claude Code version moved it; which steps fail over and over; what changed, and when. |
| **Delivery** | Commits, merged PRs, time to merge, rework, cost per commit, Claude-assisted changes. |
| **Settings** | Teams as totals, one-time developer invites, the organization's names, floor, retention, GitHub, OpenRouter prices. |
| **Your page** | Your own week against your own median, and your cost per session over eight weeks, with the changes that explain it. |

## Screens

<table>
  <tr>
    <td width="50%"><img src="docs/screens/overview.png" alt="Overview: this week's stories, rollout progress, and the cache hit rate with the changes of each week drawn on it"><br><sub><b>Overview</b> · what happened this week, and the changes behind each line</sub></td>
    <td width="50%"><img src="docs/screens/artifacts.png" alt="Artifacts: each skill, command, MCP server and instructions file, with the people using it this week and a 12-week trend"><br><sub><b>Artifacts</b> · who uses each one, and the five-person floor</sub></td>
  </tr>
  <tr>
    <td><img src="docs/screens/artifact-detail.png" alt="Did it help? on /deploy-check: retry loops per 100 sessions for the same 22 people, with it and without it"><br><sub><b>An artifact's page</b> · did it help? the same people with and without it</sub></td>
    <td><img src="docs/screens/delivery.png" alt="Delivery: pull requests merged, time to merge, reverts and cost per commit, by repository"><br><sub><b>Delivery</b> · spend → shipped work, per repository</sub></td>
  </tr>
  <tr>
    <td><img src="docs/screens/me.png" alt="The private page of one invented engineer: their week against their own median, and their cost per session over eight weeks"><br><sub><b>Your page</b> · private link, own medians, no ranking</sub></td>
    <td><img src="docs/screens/settings.png" alt="Settings: the server, the teams roster, the floor, prices and one-time developer invites"><br><sub><b>Settings</b> · server, teams and one-time developer invites</sub></td>
  </tr>
</table>

<p align="center"><sub>Real server-rendered screens of the Acme demo, a made-up organization. No React, no npm build, no external asset CDN.</sub></p>

## Architecture

![Architecture: Claude Code sends hook events to one Cardo Flash server over https, weekly rollups stay in SQLite, one page reads them](docs/readme/architecture.svg)

<p align="center"><sub>Claude Code's hooks send their whole payload to your server over https. The server keeps counts and names, and drops prompts, code, file paths and tool arguments before anything is written.</sub></p>

## Quick start: the admin

Read [Before you install](docs/ADMIN.md#before-you-install) first: six limits of this version, such as who can link a code to a person, with what to do about each.

There is no shared download server. You build cardo-flash from this repository and serve it yourself, so every binary your server and your developers' machines run comes from source you can read. Two ways:

- **Docker Compose**, in [deploy/](deploy/README.md). One Linux host with Docker. It builds the release, starts the server, and puts Caddy in front for HTTPS and for the files a developer's machine downloads when it enrolls.
- **A `systemd` service**, in the [admin guide](docs/ADMIN.md). Build the release on a workstation with `make release`, put `dist/` on any web server your machines can reach, and run its `install.sh` on a Linux server.

Either way the server creates its salt, its server id and an admin token, and prints the token. Open the login page and paste the token into the form:

```text
https://cardo.example.com/login
```

Then, in **Settings → Developers**, create a one-time invite and send it to a developer. The invite expires in seven days, can be revoked, and stores only its SHA-256. The admin token is not a developer invite.

## Connect a developer

The owner creates a one-time invite in **Settings → Developers** and sends the link. The admin token never goes to a developer.

```sh
curl -fsSL "https://cardo.example.com/enroll.sh?i=<invite>" | sh
```

The script refuses a plain `http://` server on another machine, checks the server health and your settings file, posts the email once, backs up `~/.claude/settings.json`, adds the telemetry `env` keys (a value one of them had is replaced, and `--remove` puts it back) and 8 HTTP hooks without changing any other key in the file, none of them one whose answer Claude Code would let approve a permission prompt (the file ends up readable only by you, because it now holds the ingest token), and removes the temporary binary. If another tool already set where Claude Code sends telemetry, it stops before the invite is spent; `--replace-otel` replaces it on purpose. The invite is spent on the first successful enrollment and is not kept on the machine.

A spent invite can still fetch the removal script:

```sh
curl -fsSL "https://cardo.example.com/enroll.sh?i=<invite>" | sh -s -- --remove
```

`--remove` takes out what enrollment put into the settings file and puts back any value it replaced; your other settings and later edits stay. It then deletes this machine's binding file. The server is not told: it keeps what the machine already sent, the raw events until the retention period ends and the weekly totals for good.

## What it measures

| Measure | Meaning | Why it is there |
|---|---|---|
| Active people | People with a session this week | Separates "nobody uses it" from "nobody installed it". |
| Sessions | Claude Code sessions with events | The unit of work, not a productivity score. |
| Spend | Claude Code's own cost figures, and a price table where it gives none | An estimate, not the invoice; the table-priced share is labeled. |
| Commits / PRs merged | Shipped work from GitHub or OTel counters | The denominator for cost per change. |
| Failed calls / 100 | Tool calls that failed, per 100 | A rate that always carries its volume. |
| Loops + compactions / 100 | Retry and context-burn signals | Where a session spends effort instead of shipping. |
| Cost per commit | Spend divided by commits | A starting point, not a score for a person. |
| Artifact reach | Distinct people who loaded the artifact | Named only at five people; below that: `other`. |

Every rate sits beside the volume that produced it. A missing observation is **"not observed"**, not zero. A model with no known price is **"unpriced"**, never `$0.00`.

## Privacy

- No prompts, code, file paths or tool parameters are stored. Claude Code sends some of them in hook events, for example a tool's input with each permission request, or the whole line when a prompt starts with a slash command; the server drops them on arrival. A plain prompt is not sent: enrollment does not register the hook that carries it, and sets Claude Code's prompt logging to off (a shell variable or a managed settings file can still override that).
- Email addresses are hashed at receipt with a server salt; the address is not stored.
- The admin screens never select a person, though in a small week a few totals can be one person's ([Before you install](docs/ADMIN.md#before-you-install) lists them). The only person-level page is `/me`, behind a link only that person gets: the enroll command prints it on their machine, and only that machine can ask for a new one, though enrolling the same email again replaces it (the server does not check that an email is the typist's). Whoever runs the server can still reach a person's data; [Before you install](docs/ADMIN.md#before-you-install) says how and what to do about it.
- A home-grown artifact is named only when at least five people used it in the week. A name that matches the organization's own patterns is named at any count.
- Nothing leaves your network by default, except what an agent you connect to `/mcp` sends to its own model provider. The only outbound calls are optional: GitHub sync for the repositories you name, and opt-in OpenRouter price sync. The Compose setup's default certificate comes from Let's Encrypt, which needs the server's name in public DNS and ports 80 and 443 open to the internet; for a server only your network reaches, use your organization's certificate ([Compose guide](deploy/README.md)).

The full contract is in [`SPEC.md`](SPEC.md) and the plain-language [privacy page](docs/site/privacy.html).

## One binary, one file, one page

- **Go + embedded templates + embedded assets.** No React, no npm build in the product, no external CDN.
- **SQLite with rollups.** Raw events expire after 90 days; weekly rollups stay. Every page query is pinned to a covering index.
- **Linux + systemd.** The server target is a Linux box. A developer laptop can be macOS or Linux.
- **One server binding per developer.** A second server is refused unless `--switch` is explicit.
- **One-time developer invites.** Separate from the admin token, revocable, expiring, hashed at rest.

## Docs

- [Plain-language docs](docs/site/index.html): install, connect a developer, read the dashboard, operate the server.
- [Docker Compose](deploy/README.md): run the server and HTTPS on one Docker host; who should hold the salt and the admin token.
- [Admin guide](docs/ADMIN.md): install as a `systemd` service, first login, settings, backup, TLS, troubleshooting.
- [Developer guide](docs/DEVELOPER.md): enroll, verify tracking, remove, switch, privacy.
- [Architecture](ARCH.md) · [Data model](ENTITIES.md) · [Screens and API](UI.md) · [Spec](SPEC.md) · [Benchmark](BENCH.md)
- [Security](SECURITY.md): how to report a problem privately, and the limits already known.

## Development

```sh
make check                 # go vet, go test ./... -count=1, gofmt
make release VERSION=0.2.0 BASE_URL=https://releases.example.com/cardo-flash # four static binaries + checksums + install.sh
```

The product build is Go only. Playwright is a development-only dependency for the screenshots and landing previews:

```sh
npm install
npm run screenshots
node scripts/landing-shot.mjs
```

<br>

<p align="center"><sub>cardo-flash · work, not vibes</sub></p>
