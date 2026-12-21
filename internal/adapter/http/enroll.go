// The enrollment HTTP surface: GET /enroll.sh, POST /v1/enroll and POST /v1/me.
//
// GET /enroll.sh?i=<invite> is the one command a developer runs on their own machine
// (SPEC: Enrollment). The generated script detects OS and architecture, downloads the same
// release the server runs to a temp directory, verifies its sha256, runs `cardo-flash enroll`
// and deletes everything it downloaded. No jq, python or node: plain POSIX sh, curl and tar,
// the same helpers install.sh uses; wget only for plain-http downloads from this same machine.
// Without an invite, or with one already spent, the script enrolls nothing: it runs only the
// two commands an enrolled machine may need later, `--me` and `--remove`, and carries no
// token. A wrong invite answers 404.
//
// POST /v1/enroll records one enrollment: the email is hashed with the salt at receipt and
// nothing else about the person is kept. The answer carries the link to the person's own page
// and the key their machine keeps; POST /v1/me trades that key for a new link. Neither is ever
// shown to the admin.
//
// Privacy: no handler here ever logs, echoes or stores the email or the token. Error messages
// are generic on purpose; the tests byte-sweep the responses and the database for both values.
package httpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/app/enroll"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/platform"
)

// Enroller is the server-side enrollment use case (internal/app/enroll.Service), declared by its
// one consumer here (the Prober/Ingestor pattern in server.go).
type Enroller interface {
	Prepare(email string) (string, error)
	Record(ctx context.Context, pseudonym, appVersion string) (domain.Enrollment, error)
}

// enrollSettings reads the owner's public address from the settings table. A nil settings means
// the config and the request decide it.
type enrollSettings interface {
	Get(ctx context.Context, key string) (string, error)
}

// maxEnrollBody bounds the enrollment POST: a small JSON object. Over it: 413, nothing read.
const maxEnrollBody = 8 << 10

// EnrollInviteStore is the invitation side of enrollment: resolve a one-time token before the
// enrollment and consume it after. The SQLite store implements it; tests may pass a fake.
type EnrollInviteStore interface {
	ResolveEnrollInvite(ctx context.Context, raw string) (domain.EnrollInvite, error)
	FindEnrollInvite(ctx context.Context, raw string) (domain.EnrollInvite, error)
	ConsumeEnrollInvite(ctx context.Context, id, reservation string) error
	ReleaseEnrollInvite(ctx context.Context, id, reservation string) error
	SettleEnrollInvite(ctx context.Context, id, reservation string) error
}

// PersonalLinks gives each enrolling person the link to their own page and lets their machine
// ask for a new one. The SQLite store implements it. Only these two routes reach it: no admin
// handler can mint, list or open a person's link.
type PersonalLinks interface {
	IssuePersonalLink(ctx context.Context, code string) (token, key string, err error)
	RenewPersonalLink(ctx context.Context, key string) (string, error)
}

// enrollHandlers carries the registration-time dependencies.
type enrollHandlers struct {
	svc      Enroller
	cfg      platform.Config
	version  string
	name     string // this server's display name (its host name)
	settings enrollSettings
	invites  EnrollInviteStore
	links    PersonalLinks // nil enrolls without a page link (tests that do not look at one)
}

// RegisterEnroll mounts the enrollment routes on the server's mux (cmd wires the real use case;
// tests wire fakes and a real store).
func RegisterEnroll(mux *http.ServeMux, svc Enroller, cfg platform.Config, version string, settings enrollSettings, invites EnrollInviteStore, links PersonalLinks) {
	name, _ := os.Hostname()
	h := &enrollHandlers{svc: svc, cfg: cfg, version: version, name: name, settings: settings, invites: invites, links: links}
	mux.HandleFunc("GET /enroll.sh", h.enrollSh)
	mux.HandleFunc("POST /v1/enroll", h.enroll)
	mux.HandleFunc("POST /v1/me", h.renewMe)
}

// invite resolves a one-time invite to its id. An invite is the only way to enroll: there is no
// shared enrollment token and no open registration, so every enrollment spends one invite the
// admin created. Lookup is by hash inside the store, so a raw invite never appears in a database
// row or a log line.
func (h *enrollHandlers) invite(ctx context.Context, raw string) (string, bool) {
	if h.invites == nil || raw == "" {
		return "", false
	}
	inv, err := h.invites.ResolveEnrollInvite(ctx, raw)
	if err != nil {
		return "", false
	}
	return inv.ID, true
}

// enrollSh serves the one-shot enrollment script for the invite in ?i=. With no invite, or with
// one that was already used (revoked since or not), it serves the script for an enrolled machine:
// `--me` and `--remove` only, with no token in it, so a person can always get a new page link or
// take cardo-flash off their machine. Any other invite answers 404.
func (h *enrollHandlers) enrollSh(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("i")
	_, valid := h.invite(r.Context(), token)
	local := false
	if !valid {
		switch {
		case token == "":
			local = true
		case h.invites != nil:
			if inv, err := h.invites.FindEnrollInvite(r.Context(), token); err == nil && inv.UsedAt > 0 {
				local = true
			}
		}
		if !local {
			http.NotFound(w, r)
			return
		}
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, EnrollScript(ScriptParams{
		ServerURL:  h.serverURL(r),
		ServerID:   h.cfg.ServerID,
		Token:      token,
		Version:    h.version,
		ReleaseURL: h.cfg.ReleaseURL,
		Local:      local,
	}))
}

// serverURL is where the developer machine will send telemetry. The owner's public URL wins
// (Settings, then config.json or CARDO_FLASH_PUBLIC_URL), the same order the invite links use, so
// a second proxy in front of the server cannot turn the https address into an http one. The
// request is the fallback for an install that names no public URL.
func (h *enrollHandlers) serverURL(r *http.Request) string {
	if h.settings != nil {
		if v, err := h.settings.Get(r.Context(), keyPublicURL); err == nil {
			if base := strings.TrimRight(strings.TrimSpace(v), "/"); base != "" {
				return base
			}
		}
	}
	if base := strings.TrimRight(strings.TrimSpace(h.cfg.PublicURL), "/"); base != "" {
		return base
	}
	return requestBaseURL(r)
}

// requestBaseURL is this server as the caller saw it. A TLS reverse proxy in front is reflected
// via X-Forwarded-Proto so the merged settings point at the public scheme.
func requestBaseURL(r *http.Request) string {
	scheme := "http"
	if r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

type enrollRequest struct {
	Email      string `json:"email"`
	Token      string `json:"token"`
	AppVersion string `json:"app_version"`
}

type enrollResponse struct {
	OK       bool   `json:"ok"`
	ServerID string `json:"server_id"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	// MeURL is the enrolled person's own page; MeKey is what their machine keeps to ask for a
	// new link. Both go only to the machine that enrolled.
	MeURL string `json:"me_url,omitempty"`
	MeKey string `json:"me_key,omitempty"`
	// IngestToken is what the machine's hooks and telemetry present. It is answered here, to a
	// POST that spent an invite, and never written into the script a GET serves, so a link
	// preview or a proxy log that fetched the invite link holds no way to send data.
	IngestToken string `json:"ingest_token,omitempty"`
}

// enroll records one enrollment. The email is hashed inside the use case before it can reach
// storage; the response carries the server's identity, the ingest token and the person's own
// page link, never the email or the code.
func (h *enrollHandlers) enroll(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxEnrollBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "request body exceeds maximum allowed size", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "read request body", http.StatusBadRequest)
		return
	}
	var req enrollRequest
	if err := json.Unmarshal(body, &req); err != nil {
		// The message names the shape, never the content.
		http.Error(w, `expected {"email":...,"token":...,"app_version":...}`, http.StatusBadRequest)
		return
	}
	inviteID, ok := h.invite(r.Context(), req.Token)
	if !ok {
		http.Error(w, "invalid or used invite", http.StatusUnauthorized)
		return
	}

	// Reserve the invite before writing the enrollment. The compare-and-set in the store is what
	// makes the link one-time under concurrent requests; the rollback releases it only for the
	// reservation this request made. The reservation is random, so the invite row never holds
	// the pseudonym of whoever used it.
	code, err := h.svc.Prepare(req.Email)
	if err != nil {
		if errors.Is(err, enroll.ErrBadEmail) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Error(w, "enrollment failed", http.StatusInternalServerError)
		return
	}
	reservation, err := platform.RandomHex(16)
	if err != nil {
		http.Error(w, "enrollment failed", http.StatusInternalServerError)
		return
	}
	if cerr := h.invites.ConsumeEnrollInvite(r.Context(), inviteID, reservation); cerr != nil {
		http.Error(w, "invalid or used invite", http.StatusUnauthorized)
		return
	}
	if _, err := h.svc.Record(r.Context(), code, req.AppVersion); err != nil {
		// A storage failure says nothing about the request.
		_ = h.invites.ReleaseEnrollInvite(r.Context(), inviteID, reservation)
		http.Error(w, "enrollment failed", http.StatusInternalServerError)
		return
	}
	resp := enrollResponse{OK: true, ServerID: h.cfg.ServerID, Name: h.name, Version: h.version, IngestToken: h.cfg.IngestToken}
	if h.links != nil {
		// The person's own page: the link and the key go to the machine that enrolled, once.
		// Without the key the person could never ask for a new link, so a failure here fails
		// the enrollment and gives the invite back.
		token, key, lerr := h.links.IssuePersonalLink(r.Context(), code)
		if lerr != nil {
			_ = h.invites.ReleaseEnrollInvite(r.Context(), inviteID, reservation)
			http.Error(w, "enrollment failed", http.StatusInternalServerError)
			return
		}
		resp.MeURL = h.serverURL(r) + "/me#t=" + token
		resp.MeKey = key
	}
	// The enrollment stands; the invite forgets its label. A failure here leaves a label behind
	// but must not fail an enrollment that already happened.
	_ = h.invites.SettleEnrollInvite(r.Context(), inviteID, reservation)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(resp)
}

// renewMe answers POST /v1/me: an enrolled machine presents the key it kept from enrollment and
// gets a new link to its person's own page; the old link stops working. The admin token opens
// nothing here.
func (h *enrollHandlers) renewMe(w http.ResponseWriter, r *http.Request) {
	if h.links == nil {
		http.NotFound(w, r)
		return
	}
	token, err := h.links.RenewPersonalLink(r.Context(), bearer(r))
	if errors.Is(err, enroll.ErrUnknownKey) {
		http.Error(w, enroll.ErrUnknownKey.Error(), http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "new link failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(meLinkResponse{MeURL: h.serverURL(r) + "/me#t=" + token})
}

// meLinkResponse is POST /v1/me's answer.
type meLinkResponse struct {
	MeURL string `json:"me_url"`
}

// ScriptParams are the values baked into the generated enroll.sh.
type ScriptParams struct {
	ServerURL  string // where the developer machine sends telemetry
	ServerID   string
	Token      string // the one-time invite; never stored on the developer machine
	Version    string // the running server's version = "the same release"
	ReleaseURL string // where the release artifacts are served
	Local      bool   // no invite, or a spent one: the script runs only `--me` and `--remove`
}

// EnrollScript renders the one-shot enrollment script (POSIX sh). It is a pure function so the
// shape can be tested without a server. Quoting: every baked value goes in single quotes with
// embedded quotes escaped, so a hostile token cannot break out of its assignment.
func EnrollScript(p ScriptParams) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	credentialURL := p.ServerURL + "/enroll.sh?i=" + p.Token
	localURL := p.ServerURL + "/enroll.sh"
	w("#!/bin/sh")
	w("# cardo-flash enrollment, generated by the server at %s.", shq(p.ServerURL))
	w("#")
	if p.Local {
		w("#   curl -fsSL %s | sh -s -- --me       a new link to your own page", shq(localURL))
		w("#   curl -fsSL %s | sh -s -- --remove   take cardo-flash off this machine", shq(localURL))
		w("#")
		w("# This script enrolls nothing and carries no token. It runs the two commands a machine")
		w("# that already enrolled may need. --me asks the server for a new link to your own page")
		w("# with the key this machine kept at enrollment; the old link stops working. --remove")
		w("# takes out what enrollment put into the Claude Code settings and puts back what it")
		w("# replaced; your other settings and later edits stay.")
	} else {
		w("#   curl -fsSL %s | sh", shq(credentialURL))
		w("#   curl -fsSL %s | sh -s -- --email you@example.org", shq(credentialURL))
		w("#")
		w("# One command on this machine: it detects OS and architecture, downloads the same release")
		w("# the server runs to a temp directory, verifies the sha256, runs `cardo-flash enroll`, and")
		w("# deletes everything it downloaded - no binary is left behind. The invite is one-time and")
		w("# is used only for the enrollment POST; the enroll command does not keep it. It reaches")
		w("# the binary in the environment, not on its command line, where other users' ps shows it.")
	}
	w("#")
	w("# The enroll POST carries your email and its answer the ingest token the hooks send, so the")
	w("# server and the release must be https; plain http is accepted only on this same machine.")
	w("set -eu")
	w("")
	w("SERVER_URL=%s", shq(p.ServerURL))
	w("SERVER_ID=%s", shq(p.ServerID))
	if !p.Local {
		w("INVITE=%s", shq(p.Token))
	}
	w("VERSION=%s", shq(p.Version))
	w("BASE_URL=%s", shq(p.ReleaseURL))
	w("")
	w("log() { printf '%%s\\n' \"$*\"; }")
	w("die() { printf 'enroll.sh: %%s\\n' \"$*\" >&2; exit 1; }")
	w("")
	w("# https, or plain http only to this machine; checked before anything is downloaded.")
	w("secure() {")
	w("  case \"$1\" in")
	w("    http://*@*) return 1 ;;")
	w("    https://* | file://* | http://127.0.0.1 | http://127.0.0.1[:/]* | http://localhost | http://localhost[:/]* | http://\\[::1\\]*) return 0 ;;")
	w("  esac")
	w("  return 1")
	w("}")
	w("secure \"$SERVER_URL\" || die \"the server address $SERVER_URL is plain http to another machine; ask the owner for its https address\"")
	w("secure \"$BASE_URL\" || die \"the release address $BASE_URL is plain http to another machine; ask the owner to serve releases over https\"")
	if p.Local {
		w("")
		w("case \"${1-}\" in")
		w("  --me | --remove) ;;")
		w("  *) die \"this link does not enroll a machine; add --me for a new link to your own page, or --remove to take cardo-flash off this machine: curl -fsSL '$SERVER_URL/enroll.sh' | sh -s -- --me\" ;;")
		w("esac")
	}
	w("")
	w("case \"$(uname -s)\" in")
	w("  Linux) OS=linux ;;")
	w("  Darwin) OS=darwin ;;")
	w("  *) die \"unsupported operating system: $(uname -s)\" ;;")
	w("esac")
	w("case \"$(uname -m)\" in")
	w("  x86_64 | amd64) ARCH=amd64 ;;")
	w("  aarch64 | arm64) ARCH=arm64 ;;")
	w("  *) die \"unsupported architecture: $(uname -m)\" ;;")
	w("esac")
	w("")
	w("fetch() { # fetch URL DEST")
	w("  if command -v curl >/dev/null 2>&1; then")
	w("    curl -fsSL --proto-redir =https \"$1\" -o \"$2\" || die \"download failed: $1\"")
	w("  else")
	w("    # wget has no option that refuses a redirect to plain http, so it fetches plain-http")
	w("    # addresses only: the checks above allow those only on this same machine.")
	w("    case \"$1\" in")
	w("      https://*) die \"curl is required to download $1: wget cannot refuse a redirect to plain http\" ;;")
	w("    esac")
	w("    command -v wget >/dev/null 2>&1 || die \"curl is required\"")
	w("    wget -q -O \"$2\" \"$1\" || die \"download failed: $1\"")
	w("  fi")
	w("}")
	w("")
	w("sha256_of() { # sha256_of FILE -> hex digest on stdout")
	w("  if command -v sha256sum >/dev/null 2>&1; then")
	w("    sha256sum \"$1\" | cut -d' ' -f1")
	w("  elif command -v shasum >/dev/null 2>&1; then")
	w("    shasum -a 256 \"$1\" | cut -d' ' -f1")
	w("  elif command -v openssl >/dev/null 2>&1; then")
	w("    openssl dgst -sha256 \"$1\" | awk '{print $NF}'")
	w("  else")
	w("    die \"sha256sum, shasum or openssl is required to verify the download\"")
	w("  fi")
	w("}")
	w("")
	w("TMP=\"$(mktemp -d)\"")
	w("trap 'rm -rf \"$TMP\"' 0")
	w("trap 'exit 1' 1 2 3 15")
	w("")
	w("# The same release the server runs. A dev build has no release of its own; fall back to the")
	w("# VERSION pointer the install script uses.")
	w("REL=\"$VERSION\"")
	w("case \"$REL\" in")
	w("  dev)")
	w("    fetch \"$BASE_URL/VERSION\" \"$TMP/VERSION\"")
	w("    REL=\"$(tr -d ' \\t\\r\\n' <\"$TMP/VERSION\")\"")
	w("    ;;")
	w("esac")
	w("case \"$REL\" in")
	w("  '' | *[!0-9A-Za-z._-]*) die \"bad version: '$REL'\" ;;")
	w("esac")
	w("")
	w("NAME=\"cardo-flash_${REL}_${OS}_${ARCH}\"")
	w("log \"downloading $NAME\"")
	w("fetch \"$BASE_URL/$NAME.tar.gz\" \"$TMP/$NAME.tar.gz\"")
	w("fetch \"$BASE_URL/$NAME.tar.gz.sha256\" \"$TMP/$NAME.tar.gz.sha256\"")
	w("")
	w("ACTUAL=\"$(sha256_of \"$TMP/$NAME.tar.gz\" | tr 'A-F' 'a-f')\"")
	w("EXPECTED=\"$(cut -d' ' -f1 <\"$TMP/$NAME.tar.gz.sha256\" | tr 'A-F' 'a-f')\"")
	w("if [ -z \"$EXPECTED\" ] || [ \"$ACTUAL\" != \"$EXPECTED\" ]; then")
	w("  die \"checksum mismatch for $NAME.tar.gz\"")
	w("fi")
	w("tar -xzf \"$TMP/$NAME.tar.gz\" -C \"$TMP\"")
	w("[ -x \"$TMP/cardo-flash\" ] || die \"$NAME.tar.gz did not contain the cardo-flash binary\"")
	w("")
	w("# stdin stays off the binary: under `curl | sh` the script itself is still streaming there.")
	if p.Local {
		w("\"$TMP/cardo-flash\" enroll \"$@\" </dev/null")
	} else {
		w("# Extra flags pass through: sh -s -- --email you@example.org")
		w("case \"${1-}\" in")
		w("  --me | --remove) \"$TMP/cardo-flash\" enroll \"$@\" </dev/null ;;")
		w("  *)")
		w("    log \"enrolling with $SERVER_URL\"")
		w("    CARDO_FLASH_INVITE=\"$INVITE\" \"$TMP/cardo-flash\" enroll --server \"$SERVER_URL\" --server-id \"$SERVER_ID\" ${1+\"$@\"} </dev/null")
		w("    ;;")
		w("esac")
	}
	w("# The trap removes the temp directory - no binary is left behind.")
	return b.String()
}

// shq single-quotes one value for POSIX sh, escaping embedded single quotes.
func shq(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
