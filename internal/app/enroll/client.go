package enroll

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/port"
)

// ServerAPI is the enrollment surface of exactly one server: the health gate, the one-time
// enrollment POST and the request for a new page link. The implementation is
// internal/adapter/http (enrollclient.go); tests replace it. The email goes to Enroll only and is
// hashed server-side at receipt (SPEC: Enrollment).
type ServerAPI interface {
	Health(ctx context.Context) (Health, error)
	Enroll(ctx context.Context, email, token, appVersion string) (Result, error)
	// RenewMe trades the key this machine kept for a new link to its person's own page.
	RenewMe(ctx context.Context, key string) (string, error)
}

// Health is what /healthz answers after its write/read probe.
type Health struct {
	OK          bool
	DB          string
	ServerID    string
	SaltVersion string
	Version     string
}

// Result is what POST /v1/enroll answers: the server identifies itself and hands over the
// person's own page link and the key that can ask for a new one.
type Result struct {
	ServerID    string
	Name        string
	MeURL       string
	MeKey       string
	IngestToken string // what the hooks and telemetry present; written into Claude Code settings
}

// SettingsFile is the Claude Code settings file this enrollment writes to
// (internal/adapter/claude.SettingsFile).
type SettingsFile interface {
	// Check reports what would stop Write (a file that is not JSON, another tool's telemetry
	// route) without writing anything. Enroll calls it before the invite is spent.
	Check(t SettingsTarget) error
	// Write merges the telemetry env, the ingest token and the eight hooks for t's server,
	// keeping the pre-merge file as a backup the first time. Returns the pre- and post-merge
	// bytes for the diff, and the record of every env key it changed.
	Write(t SettingsTarget) (before, after []byte, record map[string]EnvChange, err error)
	// Remove takes out what enrollment put in: the owners' hooks, and each recorded env key
	// put back while it still holds what enroll wrote. exact is true when the file is back to
	// its pre-enrollment bytes.
	Remove(owners []Owner, record map[string]EnvChange) (exact bool, err error)
	// Restore puts the file back to before, the bytes Write read, while it still holds exactly
	// after, the bytes Write left; an empty before means there was no file, and it is deleted.
	// restored is false, and nothing is written, when the file changed in between.
	Restore(before, after []byte) (restored bool, err error)
}

// Binding is ~/.cardo-flash/client.json (0600) — the one-server binding. It carries no invite,
// no ingest token and no email: the invite is used once at enrollment and dropped, and the
// email never leaves the POST that hashes it (SPEC: Install - developer). MeKey is the one
// secret of ours it keeps: it opens nothing, and only asks the server for a new link to this
// person's own page.
//
// SettingsEnv records each env key enrollment changed in Claude Code's settings: a hash of the
// value it wrote and the value the key held before. --remove uses it to take out only what
// enrollment put in. A value held before can be another tool's, which is why the file stays
// 0600 beside the settings file that already holds it.
type Binding struct {
	ServerURL   string               `json:"server_url"`
	ServerID    string               `json:"server_id"`
	EnrolledAt  int64                `json:"enrolled_at"`
	MeKey       string               `json:"me_key,omitempty"`
	SettingsEnv map[string]EnvChange `json:"settings_env,omitempty"`
}

// Options are the effective values of one `cardo-flash enroll` invocation.
type Options struct {
	ServerURL   string
	ServerID    string
	Token       string // the one-time invite, used once for the POST; never written to disk
	Email       string
	AppVersion  string
	Switch      bool // allow rebinding from another server
	ReplaceOTel bool // replace a telemetry endpoint another tool set (--replace-otel)
}

// Report is what the caller prints: the diff (env and hooks only) and the server name.
type Report struct {
	ServerURL       string
	ServerID        string
	ServerName      string
	SettingsPath    string
	SettingsCreated bool
	BackupPath      string
	ChangedKeys     []string // top-level settings keys that changed - exactly [env hooks]
	EnvKeys         []string // env keys written or updated
	HooksEvents     int
	HooksURL        string
	SwitchedFrom    string // previous server_url when --switch rebound the machine
	MeURL           string // the person's own page; empty when the server issued none
	OTelReplaced    string // the telemetry endpoint another tool had set, replaced on request
}

// RemoveReport is what `enroll --remove` did.
type RemoveReport struct {
	SettingsPath string
	Exact        bool   // true when the file is back to its pre-enrollment bytes
	BackupPath   string // the pre-enrollment backup, when it is still there to compare
	StateRemoved bool
}

// Client is the developer-side enrollment flow. Paths are injected so tests own a whole tree;
// cmd points them at ~/.cardo-flash/client.json and ~/.claude/settings.json. Clock is the one
// source of time (port.Clock): tests freeze the enrollment stamp.
type Client struct {
	API          ServerAPI
	Settings     SettingsFile
	Clock        port.Clock
	StatePath    string
	SettingsPath string
}

// ErrNotThisServer is the health-gate refusal: the URL answers, but not as the server we were
// told to join. The refusal names the ids, never a secret.
var ErrNotThisServer = errors.New("the server does not match the one you were told to join")

// Enroll binds this machine to exactly one server (SPEC: Install - developer). The order is
// chosen so that a failure writes nothing it cannot undo: the health gate first, then the POST
// (a bad invite must leave the machine untouched), and only then the settings merge and the
// binding. Everything that can be checked before the POST is (Settings.Check), because the POST
// spends the one-time invite: a failure after it cannot be retried with the same invite. Such a
// failure leaves the settings file as it was (the settings write is atomic, and a failed binding
// write puts back the bytes it replaced, so a machine that was enrolled before stays enrolled),
// and its error says a new invite is needed.
func (c *Client) Enroll(ctx context.Context, opts Options) (Report, error) {
	server := strings.TrimRight(strings.TrimSpace(opts.ServerURL), "/")
	if server == "" || opts.ServerID == "" {
		return Report{}, errors.New("--server and --server-id are required")
	}
	if err := CheckServerURL(server); err != nil {
		return Report{}, fmt.Errorf("%w; nothing was written", err)
	}

	// Health gate + probe: the URL must answer as a healthy cardo-flash server AND as the one
	// server this enrollment is bound to (its id from /healthz must match --server-id), with a
	// salt in place — without one, pseudonyms could not be made and nothing would join up.
	h, err := c.API.Health(ctx)
	if err != nil {
		return Report{}, fmt.Errorf("the server at %s is not reachable or not healthy; nothing was written: %w", server, err)
	}
	if !h.OK || h.DB != "rw" {
		return Report{}, fmt.Errorf("the server at %s failed its health probe; nothing was written", server)
	}
	if h.SaltVersion == "" {
		return Report{}, fmt.Errorf("the server at %s has no salt; nothing was written", server)
	}
	if h.ServerID != opts.ServerID {
		return Report{}, fmt.Errorf("%w: %s reports server id %q, the enroll command was given %q", ErrNotThisServer, server, h.ServerID, opts.ServerID)
	}

	// One server per developer: an existing binding to another server aborts unless --switch.
	old, oldRaw, hasOld, err := readBinding(c.StatePath)
	if err != nil {
		return Report{}, err
	}
	switchedFrom := ""
	if hasOld && (old.ServerURL != server || old.ServerID != opts.ServerID) {
		if !opts.Switch {
			return Report{}, fmt.Errorf("this machine is already enrolled to %s (server id %s); run `cardo-flash enroll --switch` to move it to %s", old.ServerURL, old.ServerID, server)
		}
		switchedFrom = old.ServerURL
	}

	// The entries this enrollment may replace: this server's, and those of the server the
	// machine was enrolled to before, with the record of what that enrollment changed.
	target := SettingsTarget{
		ServerURL: server, ServerID: opts.ServerID,
		Owners: []Owner{{ServerURL: server, ServerID: opts.ServerID}}, Prior: map[string]EnvChange{},
		ReplaceOTel: opts.ReplaceOTel, First: !hasOld,
	}
	if hasOld {
		target.Owners = append(target.Owners, Owner{ServerURL: old.ServerURL, ServerID: old.ServerID})
		target.Prior, target.Legacy = old.SettingsEnv, old.SettingsEnv == nil
	}
	// Anything that would stop the settings write stops it here, before the invite is spent.
	if err := c.Settings.Check(target); err != nil {
		return Report{}, err
	}

	// The one-time POST: the email travels exactly once and the server hashes it at receipt.
	res, err := c.API.Enroll(ctx, opts.Email, opts.Token, opts.AppVersion)
	if err != nil {
		return Report{}, fmt.Errorf("enrollment refused by the server; nothing was written: %w", err)
	}
	// The ingest token comes only in the answer to a POST that spent an invite, never in the
	// script anyone holding the link can download.
	target.IngestToken = res.IngestToken

	before, after, record, err := c.Settings.Write(target)
	if err != nil {
		return Report{}, fmt.Errorf("%w. The server has recorded this enrollment and the invite is now used: fix the cause, then enroll again with a new invite from the admin; your Claude Code settings were not changed", err)
	}

	// The binding is written right after the settings, before anything else can fail: without
	// it, --remove cannot tell which entries are cardo-flash's. If it cannot be written, the
	// settings go back to the bytes they held before this run. --switch keeps the old binding on disk
	// beside the new one, exactly once: the previous client.json goes to
	// client.json.cardo-flash.bak (the immediately replaced binding).
	if switchedFrom != "" {
		if err := writeFile0600(c.StatePath+".cardo-flash.bak", oldRaw); err != nil {
			return Report{}, c.undoSettings(server, opts.ServerID, before, after, record, fmt.Errorf("back up the old binding: %w", err))
		}
	}
	now := int64(0)
	if c.Clock != nil {
		now = c.Clock.Now().Unix()
	}
	bind := Binding{ServerURL: server, ServerID: opts.ServerID, EnrolledAt: now, MeKey: res.MeKey, SettingsEnv: record}
	raw, err := json.MarshalIndent(bind, "", "  ")
	if err != nil {
		return Report{}, c.undoSettings(server, opts.ServerID, before, after, record, err)
	}
	if err := writeFile0600(c.StatePath, append(raw, '\n')); err != nil {
		return Report{}, c.undoSettings(server, opts.ServerID, before, after, record, fmt.Errorf("write %s: %w", c.StatePath, err))
	}

	replaced := ""
	if ch, ok := record["OTEL_EXPORTER_OTLP_ENDPOINT"]; ok && ch.Before != nil {
		var prev string
		if json.Unmarshal(ch.Before, &prev) == nil && strings.TrimRight(prev, "/") != server {
			replaced = prev
		}
	}
	changed, envKeys, err := DiffKeys(before, after)
	if err != nil {
		return Report{}, err
	}
	hooksURL := server + "/v1/hooks"
	hooksEvents, err := countHookEvents(after, hooksURL)
	if err != nil {
		return Report{}, err
	}

	return Report{
		ServerURL:       server,
		ServerID:        opts.ServerID,
		ServerName:      res.Name,
		SettingsPath:    c.SettingsPath,
		SettingsCreated: len(before) == 0,
		BackupPath:      c.SettingsPath + ".cardo-flash.bak",
		ChangedKeys:     changed,
		EnvKeys:         envKeys,
		HooksEvents:     hooksEvents,
		HooksURL:        hooksURL,
		SwitchedFrom:    switchedFrom,
		MeURL:           res.MeURL,
		OTelReplaced:    replaced,
	}, nil
}

// undoSettings runs when the settings were written but the binding was not, so the machine is
// not left sending to a server with no client.json that --remove could go by. It puts back the
// bytes this run replaced: on a re-enrollment or --switch, the merge had already taken out the
// previous enrollment's entries, and taking out only this run's would leave the machine sending
// nowhere while its old client.json says it is enrolled. Only if the file changed in between
// does it take out this run's entries instead. cause is the binding failure; the error says
// what happened to the settings and that the invite is spent.
func (c *Client) undoSettings(server, serverID string, before, after []byte, record map[string]EnvChange, cause error) error {
	const spent = "The server has recorded this enrollment and the invite is now used: fix the cause, then enroll again with a new invite from the admin"
	restored, err := c.Settings.Restore(before, after)
	if err == nil && restored {
		return fmt.Errorf("%w. %s is back as it was before this run. %s", cause, c.SettingsPath, spent)
	}
	if err == nil {
		_, err = c.Settings.Remove([]Owner{{ServerURL: server, ServerID: serverID}}, record)
		if err == nil {
			return fmt.Errorf("%w. %s changed while enroll ran, so only this enrollment's entries were taken back out of it; if this machine was enrolled before, it no longer sends to that server either. %s", cause, c.SettingsPath, spent)
		}
	}
	return fmt.Errorf("%w. Putting %s back also failed (%v): remove the hooks for %s/v1/hooks and the OTEL_* keys by hand. %s", cause, c.SettingsPath, err, server, spent)
}

// ErrNotEnrolled is --me on a machine with no binding.
var ErrNotEnrolled = errors.New("this machine is not enrolled")

// ReadBinding reads client.json; ok is false when there is none.
func ReadBinding(path string) (Binding, bool, error) {
	b, _, ok, err := readBinding(path)
	return b, ok, err
}

// Me asks the bound server for a new link to this person's own page with the key kept at
// enrollment. The old link stops working. c.API must talk to the bound server.
func (c *Client) Me(ctx context.Context) (string, error) {
	bind, ok, err := ReadBinding(c.StatePath)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNotEnrolled
	}
	if bind.MeKey == "" {
		return "", fmt.Errorf("this machine enrolled before the server issued page links; enroll it again with a new invite to get one")
	}
	return c.API.RenewMe(ctx, bind.MeKey)
}

// Remove undoes the enrollment: what enrollment put into the settings file taken out, every
// value it replaced put back, and no binding left. Edits the developer made since are kept. The
// temp binary from enroll.sh is already gone by then (the script's trap).
func (c *Client) Remove(ctx context.Context) (RemoveReport, error) {
	_ = ctx
	bind, ok, err := ReadBinding(c.StatePath)
	if err != nil {
		return RemoveReport{}, err
	}
	backup := c.SettingsPath + ".cardo-flash.bak"
	if !ok {
		hint := ""
		if _, statErr := os.Stat(backup); statErr == nil {
			hint = fmt.Sprintf(". Your settings from before the first enrollment are in %s", backup)
		}
		return RemoveReport{}, fmt.Errorf("%w: there is no %s, so nothing tells which settings are cardo-flash's; nothing was changed%s", ErrNotEnrolled, c.StatePath, hint)
	}
	exact, err := c.Settings.Remove([]Owner{{ServerURL: bind.ServerURL, ServerID: bind.ServerID}}, bind.SettingsEnv)
	if err != nil {
		return RemoveReport{}, err
	}
	rep := RemoveReport{SettingsPath: c.SettingsPath, Exact: exact}
	if _, statErr := os.Stat(backup); statErr == nil {
		rep.BackupPath = backup
	}
	for _, p := range []string{c.StatePath, c.StatePath + ".cardo-flash.bak"} {
		if err := os.Remove(p); err == nil {
			if p == c.StatePath {
				rep.StateRemoved = true
			}
		} else if !os.IsNotExist(err) {
			return rep, fmt.Errorf("remove %s: %w", p, err)
		}
	}
	return rep, nil
}

// DiffKeys reports which top-level settings keys changed between the pre- and post-merge
// documents and which env keys inside the env block. An enrollment touches exactly env and
// hooks — that is the contract, and the tests pin it.
func DiffKeys(before, after []byte) (changed, envChanged []string, err error) {
	b, err := decodeDoc(before)
	if err != nil {
		return nil, nil, err
	}
	a, err := decodeDoc(after)
	if err != nil {
		return nil, nil, err
	}
	for k := range a {
		if !equalJSON(b[k], a[k]) {
			changed = append(changed, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			changed = append(changed, k)
		}
	}
	sort.Strings(changed)
	be, _ := b["env"].(map[string]any)
	ae, _ := a["env"].(map[string]any)
	for k, v := range ae {
		if !equalJSON(be[k], v) {
			envChanged = append(envChanged, k)
		}
	}
	for k := range be {
		if _, ok := ae[k]; !ok {
			envChanged = append(envChanged, k)
		}
	}
	sort.Strings(envChanged)
	return changed, envChanged, nil
}

func decodeDoc(raw []byte) (map[string]any, error) {
	doc := map[string]any{}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &doc); err != nil {
			return nil, fmt.Errorf("parse settings.json: %w", err)
		}
	}
	return doc, nil
}

// equalJSON compares two decoded JSON values by their canonical encoding: map key order never
// affects a comparison this way.
func equalJSON(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	ea, errA := json.Marshal(a)
	eb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ea) == string(eb)
}

// ResolveEmail finds the address to enroll with. Precedence: --email, then the terminal prompt
// (defaulting to the git identity — the address commits are authored with, which is the one the
// delivery adapter will hash), then the git identity alone when there is no terminal (curl | sh
// in a script). The prompt goes to /dev/tty, never to stdin: under `curl | sh` the script itself
// is still streaming on stdin and the binary must not read it (enroll.sh also runs it with
// < /dev/null).
func ResolveEmail(explicit, gitEmail string, input io.Reader, out io.Writer) (string, error) {
	normalize := func(addr string) (string, error) {
		addr = strings.ToLower(strings.TrimSpace(addr))
		if !looksLikeEmail(addr) {
			return "", ErrBadEmail
		}
		return addr, nil
	}
	if strings.TrimSpace(explicit) != "" {
		return normalize(explicit)
	}
	if input == nil {
		// No terminal (a scripted run): the git identity is the best answer there is — it is
		// the address the person's commits are authored with, which is the one the delivery
		// adapter hashes to the same pseudonym.
		if strings.TrimSpace(gitEmail) != "" {
			return normalize(gitEmail)
		}
		return "", errors.New("no email: pass --email you@example.org (or run where a terminal is available)")
	}
	if out != nil {
		if strings.TrimSpace(gitEmail) != "" {
			fmt.Fprintf(out, "the email you sign in to Claude Code with [%s]: ", gitEmail)
		} else {
			fmt.Fprint(out, "the email you sign in to Claude Code with: ")
		}
	}
	line, err := bufio.NewReader(input).ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("could not read an email: %w", err)
	}
	addr := strings.TrimSpace(line)
	if addr == "" {
		addr = strings.TrimSpace(gitEmail)
	}
	if !looksLikeEmail(addr) {
		return "", ErrBadEmail
	}
	return strings.ToLower(addr), nil
}

// readBinding returns the binding, the file's raw bytes (for a byte-for-byte backup) and whether
// it exists. A missing file is not an error: most machines enroll for the first time.
func readBinding(path string) (Binding, []byte, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Binding{}, nil, false, nil
		}
		return Binding{}, nil, false, fmt.Errorf("read %s: %w", path, err)
	}
	var b Binding
	if err := json.Unmarshal(raw, &b); err != nil {
		return Binding{}, nil, false, fmt.Errorf("parse %s: %w", path, err)
	}
	return b, raw, true, nil
}

// writeFile0600 writes a 0600 file, creating the parent directory (the state dir is created by
// the first enrollment). The mode is re-applied: these bytes name a server, and the file sits
// beside the server's own secrets on an owner machine.
func writeFile0600(path string, data []byte) error {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// countHookEvents counts the hook events in the merged document that point at this server's
// /v1/hooks. It is report bookkeeping, not ownership logic: which groups are ours is the settings
// adapter's isOurs decision, and the merge leaves exactly one such group per event.
func countHookEvents(after []byte, hooksURL string) (int, error) {
	doc, err := decodeDoc(after)
	if err != nil {
		return 0, err
	}
	hooks, _ := doc["hooks"].(map[string]any)
	n := 0
	for _, v := range hooks {
		enc, err := json.Marshal(v)
		if err != nil {
			return 0, err
		}
		if strings.Contains(string(enc), hooksURL) {
			n++
		}
	}
	return n, nil
}
