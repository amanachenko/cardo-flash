# Developer guide

You are joining a Cardo Flash server that someone on your team runs. For a plain-language HTML version, open [`site/connect-developer.html`](site/connect-developer.html). It explains the same command without assuming a coding background.

## How the invitation works

The owner creates a **one-time developer invite** in **Settings -> Developers** and sends you the link. The invite is yours for one machine: it expires after seven days, can be revoked, and is shown to the owner only once. It cannot open the admin page. The admin token stays with the owner.

There is no per-developer password to remember and no account to create. The whole setup is one command. You do not install a package manager, a database, or a background daemon on your laptop.

## Before you start

You need:

- macOS or Linux on your development machine (the server itself is Linux);
- `sh`, `curl` and `tar` (`wget` can stand in for `curl` only when every download is plain `http://` from this same machine: the server's address and the release it serves);
- Claude Code 2.1 or newer;
- your one-time invite link from the server owner. It looks like:

```text
https://cardo.example.com/enroll.sh?i=<invite>
```

The address must start with `https://`. The enrollment carries your email and your settings will carry the server's ingest token, so the script and the binary refuse a plain `http://` address unless the server runs on your own machine.

The invite is specific to this server and this machine's enrollment. Do not reuse it with another host.

If you would rather read the script before it runs, download it first, read it, then run it:

```sh
curl -fsSL "https://cardo.example.com/enroll.sh?i=<invite>" -o enroll.sh
less enroll.sh
sh enroll.sh
```

## Enroll

Run:

```sh
curl -fsSL "https://cardo.example.com/enroll.sh?i=<invite>" | sh
```

The script asks for your email. If you want to pass it in one line:

```sh
curl -fsSL "https://cardo.example.com/enroll.sh?i=<invite>" \
  | sh -s -- --email you@example.com
```

Use the email you sign in to Claude Code with. Claude Code puts that address on its telemetry, and the server finds your sessions by it. The script suggests your git email; if that is a different address, for example `you@users.noreply.github.com` while Claude Code knows you as `you@example.com`, type the Claude one. With a different address, your sessions still count in the organization's totals, but your own page and your team's row stay empty.

The email is sent to the server once. The server hashes it with the server salt and does not keep the address. It is used to join the team's aggregate numbers and, if you open it, your own page.

### What the script changes

It checks the server's `/healthz` and your settings file before anything is sent or written. Then:

- `~/.claude/settings.json` gets the telemetry keys in its `env` block and 8 HTTP hooks with a 1 second timeout. None of them is Claude Code's PermissionRequest hook, whose answer Claude Code would let approve or deny a permission prompt for you. Nothing else in the file changes: every other key keeps its place and its exact text, and the file keeps its indentation. Each hook carries the server's id (`/v1/hooks?sid=...`), so a later run or `--remove` can tell it from any other tool's hook.
- The first run copies your settings file to `~/.claude/settings.json.cardo-flash.bak`, as it was before you enrolled. If you had no settings file, there is nothing to copy and no backup is made.
- `~/.cardo-flash/client.json` (readable only by you) records the one server this machine is bound to: the server URL, server id, enrollment time, a key that can do one thing (ask the server for a new link to your own page), and a note of each `env` key enroll changed with the value it had before. It does not contain the invite or the email.
- The command prints `your_page:`, the link to your own page. Only you get it.
- The temporary binary downloaded by the script is deleted. You do not get a `cardo-flash` command on your PATH.

The script prints a diff. The diff should show only `env` and `hooks`.

### If Claude Code already sends telemetry somewhere

If your settings already point Claude Code's telemetry at another collector (`OTEL_EXPORTER_OTLP_ENDPOINT`, a per-signal endpoint, or OTLP headers), enroll stops and changes nothing, and your invite is not spent. Claude Code sends telemetry to one place, so joining this server means the other collector stops receiving. If that is what you want, run the same command with `--replace-otel`:

```sh
curl -fsSL "https://cardo.example.com/enroll.sh?i=<invite>" \
  | sh -s -- --replace-otel
```

`--remove` later puts the other collector's values back.

## Verify tracking

Start Claude Code as usual and do a small session. On the server's Overview, the session and its spend should appear within a minute. The session sends:

- hook events for slash commands, permission requests and denials, compaction, instructions loaded, subagents starting, model switches and session end;
- OTLP logs and metrics for cost, tokens, tool calls, commits and pull requests.

Cardo Flash stores counts, names and model identifiers. Some hook events carry more than that. Every event carries the paths of your working directory and of the session's transcript. The permission events carry the tool's input. When a prompt starts with a slash command, such as `/release-notes for the payments service`, the command event carries that whole line. Claude Code sends each hook's whole payload, so these fields travel to the server over https. The server drops them on arrival, before anything is written. A prompt that does not start with a slash command is not sent at all: enrollment does not register the hook that would carry it.

A useful first check is the server's health endpoint:

```sh
curl -fsS https://cardo.example.com/healthz
```

It answers `{"ok":true,"db":"rw",...}` only when the server can write to its database. A timeout is a network or server problem, not your Claude Code settings.

## Your own page

The enroll command prints the link to your own page, once, on your machine:

```text
your_page: https://cardo.example.com/me#t=<personal-token>
```

The page shows your sessions, spend, commits, failed calls, loops, compactions and context at the start, each with your own median. Only you get the link, and the part after `#` never reaches the server's logs. Nothing in the admin's Settings can make, list or open one, and other developers cannot open it either.

Whoever runs the server can still reach your page, in two ways. With the server's files they can read the rows behind it. With an invite they can enroll a machine under your email, which gives them a new link and stops yours and your machine's `--me` from working. So if your link stops opening and you did not ask for a new one, say so to someone you trust.

Keep the link private: anyone with it sees your page. If you lose it or share it by mistake, ask for a new one from the machine you enrolled. The old link stops opening:

```sh
curl -fsSL "https://cardo.example.com/enroll.sh" | sh -s -- --me
```

This uses the key the enroll command kept in `~/.cardo-flash/client.json`. If you enroll the same email on another machine, the key moves to that machine.

## Remove

To take Cardo Flash off this machine, run the server's enroll link with `--remove`. It needs no invite, so it works after yours was used, expired or was revoked:

```sh
curl -fsSL "https://cardo.example.com/enroll.sh" | sh -s -- --remove
```

Your original invite link works too: once used, it can only run `--me` and `--remove`.

`--remove` takes out what enrollment put in and nothing else:

- the server's hooks, found by the server id they carry;
- each `env` key enroll wrote, put back to the value it had before, or taken out if it was not there;
- `~/.cardo-flash/client.json`.

Anything you changed after enrolling stays: a key you added, a hook you added, or a value you edited on one of the telemetry keys. If nothing changed since you enrolled, the file comes back byte for byte and the backup is deleted. Otherwise the backup stays in `~/.claude/settings.json.cardo-flash.bak` for you to compare, and the command says so.

`--remove` reads `~/.cardo-flash/client.json` to know what is Cardo Flash's. If that file is gone, it changes nothing and points you to the backup.

The server is not told. It keeps what this machine already sent: the raw events until the retention period ends (90 days unless the admin changed it), and the weekly totals for good. To have those removed, ask the admin.

If the server is gone, the script cannot be downloaded. Take Cardo Flash out by hand: in `~/.claude/settings.json`, delete every hook whose `url` contains `/v1/hooks?` with the server's address, and the `env` keys enrollment added (`CLAUDE_CODE_ENABLE_TELEMETRY` and the `OTEL_` keys). `~/.claude/settings.json.cardo-flash.bak` shows what the file held before; if you have changed nothing since, copy it back. Then delete `~/.cardo-flash`.

## Switch servers

A machine is bound to exactly one server. If you change teams, run the new server's enroll URL with `--switch`:

```sh
curl -fsSL "https://new-server.example.com/enroll.sh?i=<new-invite>" \
  | sh -s -- --switch
```

It backs up the old binding, replaces the old server's telemetry values and hooks with the new server's, and keeps the record of what your settings held before the first enrollment. You should end with one server's hooks, not two.

## Troubleshooting

**`enroll.sh` returns 404.** The invite is unknown, expired or revoked before it was used, or the URL is for a different server. Ask the owner for a fresh one-time invite. An invite that was used gets the script that only runs `--me` and `--remove`, and so does the link with no invite.

**The script refuses a plain `http://` address.** Ask the owner for the server's `https://` address. Plain `http://` works only when the server runs on your own machine (`127.0.0.1` or `localhost`).

**Enroll says Claude Code already sends telemetry elsewhere.** See [If Claude Code already sends telemetry somewhere](#if-claude-code-already-sends-telemetry-somewhere). Nothing was written and the invite is still valid.

**The server is unreachable.** Check `/healthz` from your machine. The owner may have bound the server to `127.0.0.1`, or a firewall may block the port. On a remote network, use the server's public URL or VPN address.

**`--me` says the server does not know this machine's key.** Someone enrolled your email from another machine since then: you, on a second machine, or someone else. The server does not check that an email belongs to the person typing it. If it was not you, tell the owner, because whoever holds that machine can open your page. Then ask for a new invite and enroll again: that moves your page back to this machine.

**The server refuses the email.** Use a normal address with one `@` and a domain. The server accepts the address shape, hashes it, and never echoes it.

**Claude Code does not send anything.** Check that the process reads `~/.claude/settings.json` and that the `env` block is present. Restart Claude Code after enrollment. If you use a custom `CLAUDE_CONFIG_DIR`, point the enroll command at that settings file with `--settings /path/to/settings.json`. Telemetry variables set in your shell, or in a managed settings file from your organization, take precedence over this file.

**A hook times out.** Each hook has a 1 second timeout so Claude Code does not hang. While the server is slow or unreachable, for example off the VPN, each hooked event waits up to a second, Claude Code shows a hook error under the prompt, and the event is lost; the session goes on. Fix the network path, then start a new session. Before a server is shut down for good, run `--remove` on every machine.

**I need to leave.** Run `--remove`. It prints what it did; `~/.claude/settings.json` then has no hook with this server's id and no endpoint pointing at it.

## Privacy

The code counts. It does not store your prompts, code, paths or tool arguments; the ones that arrive with hook events are dropped on arrival ([Verify tracking](#verify-tracking)). The server stores model names, artifact names, timestamps, counters and hashed identities. Email addresses are hashed before storage. Raw events expire after the server's retention window; weekly rollups remain.

The admin screens never select one person. Some totals can still be one person's: the whole organization's in a week when few people were active, or the spend on a model or the sessions in an editor only you use. The server's files can show more: whoever holds the salt and the database can hash your email and find your rows. Ask the owner who has access to the server; the [admin guide](ADMIN.md#before-you-install) lists this and the other limits.

If you think a deployment is collecting more than that, do not enroll. Ask the owner for the server's `SPEC.md` and its `settings` values; the privacy contract is part of the product, not a policy page.
