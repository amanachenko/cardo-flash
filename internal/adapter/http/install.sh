#!/bin/sh
# cardo-flash installer. POSIX sh only: no bash, jq, python or node.
#
#   sh install.sh              install or upgrade (idempotent)
#   sh install.sh --uninstall  stop the service and remove the binary
#   sh install.sh --purge      --uninstall, and also delete the data dir
#
# Environment overrides:
#   CARDO_FLASH_BASE_URL   where the release artifacts are served (stamped at release time)
#   CARDO_FLASH_BIND       bind address for the server (default 127.0.0.1)
#   CARDO_FLASH_PORT       port for the server (default 8080)
#   CARDO_FLASH_DATA_DIR   data dir (default /var/lib/cardo-flash as root, ~/.cardo-flash else)
#   CARDO_FLASH_BIN_DIR    binary dir (default /usr/local/bin as root, ~/.local/bin else)

set -eu

log() { printf '%s\n' "$*"; }
die() { printf 'install.sh: %s\n' "$*" >&2; exit 1; }

# Where the release artifacts are served. The release process stamps this exact default URL in
# the copy it serves (sed, one occurrence — keep this string out of comments). An unstamped
# copy refuses to run; release.sh or the server stamps the host serving the dist/ artifacts.
BASE_URL="${CARDO_FLASH_BASE_URL:-__CARDO_FLASH_RELEASE_URL__}"
case "$BASE_URL" in
  http://*@*) die "the release location $BASE_URL has a user name in it; give the plain address" ;;
  https://* | file://* | http://127.0.0.1 | http://127.0.0.1[:/]* | http://localhost | http://localhost[:/]* | http://\[::1\]*) ;;
  http://*) die "the release location $BASE_URL is plain http to another machine; serve the dist/ artifacts over https" ;;
  *) die "no release location; set CARDO_FLASH_BASE_URL to the host serving the dist/ artifacts" ;;
esac
case "$BASE_URL" in
  *__CARDO_FLASH_RELEASE_URL__*) die "this installer is unstamped; set CARDO_FLASH_BASE_URL to the host serving the dist/ artifacts" ;;
esac

usage() {
  log "usage: sh install.sh [--uninstall] [--purge]"
}

UNINSTALL=0
PURGE=0
for arg in "$@"; do
  case "$arg" in
    --uninstall) UNINSTALL=1 ;;
    --purge) PURGE=1; UNINSTALL=1 ;;
    -h | --help) usage; exit 0 ;;
    *) usage >&2; die "unknown option: $arg" ;;
  esac
done

# ---- Platform -----------------------------------------------------------------

case "$(uname -s)" in
  Linux) OS=linux ;;
  Darwin) OS=darwin ;;
  *) die "unsupported operating system: $(uname -s)" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) ARCH=amd64 ;;
  aarch64 | arm64) ARCH=arm64 ;;
  *) die "unsupported architecture: $(uname -m)" ;;
esac

UID_NUM="$(id -u)"
if [ "$UID_NUM" = 0 ]; then
  DEFAULT_BIN_DIR="/usr/local/bin"
  DEFAULT_DATA_DIR="/var/lib/cardo-flash"
else
  DEFAULT_BIN_DIR="$HOME/.local/bin"
  DEFAULT_DATA_DIR="$HOME/.cardo-flash"
fi
BIN_DIR="${CARDO_FLASH_BIN_DIR:-$DEFAULT_BIN_DIR}"
DATA_DIR="${CARDO_FLASH_DATA_DIR:-$DEFAULT_DATA_DIR}"
BIND="${CARDO_FLASH_BIND:-127.0.0.1}"
PORT="${CARDO_FLASH_PORT:-8080}"
BIN="$BIN_DIR/cardo-flash"

# ---- Helpers ------------------------------------------------------------------

fetch() { # fetch URL DEST
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --proto-redir =https "$1" -o "$2" || die "download failed: $1"
  else
    wget_allowed "$1"
    wget -q -O "$2" "$1" || die "download failed: $1"
  fi
}

fetch_stdout() { # fetch_stdout URL
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --proto-redir =https "$1" || die "download failed: $1"
  else
    wget_allowed "$1"
    wget -qO- "$1" || die "download failed: $1"
  fi
}

# wget has no option that refuses a redirect to plain http, so it fetches plain-http addresses
# only: the release check above allows those only on this same machine, and the health poll is
# local. An https address needs curl.
wget_allowed() { # wget_allowed URL
  case "$1" in
    https://*) die "curl is required to download $1: wget cannot refuse a redirect to plain http" ;;
  esac
  command -v wget >/dev/null 2>&1 || die "curl is required"
}

sha256_of() { # sha256_of FILE -> hex digest on stdout
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | cut -d' ' -f1
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 "$1" | awk '{print $NF}'
  else
    die "sha256sum, shasum or openssl is required to verify the download"
  fi
}

poll_healthz() { # poll_healthz URL SECONDS -> 0 when {"ok":true} arrives
  health_url="$1"
  deadline="$2"
  waited=0
  while [ "$waited" -lt "$deadline" ]; do
    body="$(fetch_stdout "$health_url" 2>/dev/null || true)"
    case "$body" in
      *'"ok":true'*) return 0 ;;
    esac
    waited=$((waited + 1))
    sleep 1
  done
  return 1
}

fallback_uninstall() { # remove the service without the binary (broken state recovery)
  if [ "$OS" = linux ]; then
    if [ "$UID_NUM" = 0 ]; then
      systemctl disable --now cardo-flash.service >/dev/null 2>&1 || true
      rm -f /etc/systemd/system/cardo-flash.service
      systemctl daemon-reload >/dev/null 2>&1 || true
    else
      systemctl --user disable --now cardo-flash.service >/dev/null 2>&1 || true
      rm -f "$HOME/.config/systemd/user/cardo-flash.service"
      systemctl --user daemon-reload >/dev/null 2>&1 || true
    fi
  else
    if [ "$UID_NUM" = 0 ]; then
      launchctl bootout system/com.cardo-flash.server >/dev/null 2>&1 || true
      rm -f /Library/LaunchDaemons/com.cardo-flash.server.plist
    else
      launchctl bootout "gui/$(id -u)/com.cardo-flash.server" >/dev/null 2>&1 || true
      rm -f "$HOME/Library/LaunchAgents/com.cardo-flash.server.plist"
    fi
  fi
}

# ---- Uninstall ----------------------------------------------------------------

if [ "$UNINSTALL" = 1 ]; then
  log "stopping and removing cardo-flash..."
  if [ -x "$BIN" ]; then
    "$BIN" service uninstall --data-dir "$DATA_DIR" || fallback_uninstall
  else
    fallback_uninstall
  fi
  rm -f "$BIN"
  log "removed: $BIN"
  if [ "$PURGE" = 1 ]; then
    rm -rf "$DATA_DIR"
    log "removed: $DATA_DIR (data, salt, config)"
  else
    log "kept: $DATA_DIR (use --purge to delete the data)"
  fi
  exit 0
fi

# ---- Install ------------------------------------------------------------------

log "cardo-flash installer: $OS/$ARCH, binaries in $BIN_DIR"

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' 0
trap 'exit 1' 1 2 3 15

log "1/6 downloading release pointer"
fetch "$BASE_URL/VERSION" "$TMP/VERSION"
VERSION="$(tr -d ' \t\r\n' <"$TMP/VERSION")"
case "$VERSION" in
  '' | *[!0-9A-Za-z._-]*) die "bad version pointer: '$VERSION'" ;;
esac

NAME="cardo-flash_${VERSION}_${OS}_${ARCH}"
log "2/6 downloading $NAME.tar.gz"
fetch "$BASE_URL/$NAME.tar.gz" "$TMP/$NAME.tar.gz"
fetch "$BASE_URL/$NAME.tar.gz.sha256" "$TMP/$NAME.tar.gz.sha256"

log "3/6 verifying checksum"
ACTUAL="$(sha256_of "$TMP/$NAME.tar.gz" | tr 'A-F' 'a-f')"
EXPECTED="$(cut -d' ' -f1 <"$TMP/$NAME.tar.gz.sha256" | tr 'A-F' 'a-f')"
if [ -z "$EXPECTED" ] || [ "$ACTUAL" != "$EXPECTED" ]; then
  die "checksum mismatch for $NAME.tar.gz (got $ACTUAL, want $EXPECTED)"
fi
log "  sha256 ok"

log "4/6 installing binary"
tar -xzf "$TMP/$NAME.tar.gz" -C "$TMP"
[ -f "$TMP/cardo-flash" ] || die "$NAME.tar.gz did not contain the cardo-flash binary"
mkdir -p "$BIN_DIR"
mv "$TMP/cardo-flash" "$BIN"
chmod 755 "$BIN"

log "5/6 initializing data dir"
INIT_OUT="$("$BIN" init --data-dir "$DATA_DIR" --bind "$BIND" --port "$PORT")"
ADMIN_TOKEN="$(printf '%s\n' "$INIT_OUT" | sed -n 's/^admin_token: //p')"
PAGE_URL="$(printf '%s\n' "$INIT_OUT" | sed -n 's/^page_url: //p')"
SERVER_URL="${PAGE_URL%/}"

[ -n "$ADMIN_TOKEN" ] || die "init did not print an admin token"

log "6/6 installing and starting the service"
"$BIN" service install --data-dir "$DATA_DIR"

HEALTH_HOST="$BIND"
case "$HEALTH_HOST" in
  0.0.0.0 | :: | "") HEALTH_HOST="127.0.0.1" ;;
  *:*) HEALTH_HOST="[$HEALTH_HOST]" ;;
esac
if poll_healthz "http://$HEALTH_HOST:$PORT/healthz" 60; then
  log "  healthz ok"
else
  die "the service did not answer /healthz within 60s. Check the service log, then re-run this script: it is safe to repeat."
fi

log ""
log "cardo-flash is running."
log "  page:    $SERVER_URL/login"
if [ "$ADMIN_TOKEN" = unchanged ]; then
  log "  admin token: unchanged; use the one you have (a token rotated in Settings replaces the first)"
else
  log "  admin token (shown once; paste it into the login form): $ADMIN_TOKEN"
fi
log "  invites: open Settings -> Developers and create a one-time developer invite"
log "           (developer machines need an https address: put a TLS proxy in front first)"
log "  data:    $DATA_DIR"
case "$BIND" in
  127.0.0.1 | localhost | ::1)
    log ""
    log "  bound to $BIND: only this machine reaches it. For other machines, put a TLS proxy in"
    log "  front (docs/ADMIN.md); binding to a network address would send the admin token unencrypted."
    ;;
esac
if [ "$UID_NUM" != 0 ] && [ "$BIN_DIR" = "$HOME/.local/bin" ]; then
  case ":$PATH:" in
    *":$BIN_DIR:"*) ;;
    *) log "  note: add $BIN_DIR to PATH to run cardo-flash from a shell" ;;
  esac
fi
