// Package claude writes what Claude Code needs to send telemetry to this server: the telemetry
// env keys and eight HTTP hooks, merged into ~/.claude/settings.json and nothing else. It carries
// the same env values as Cardo's managed-settings bundle, with the endpoint pointed at the
// enrolling server, and eight of the bundle's twelve hooks (ingest.HookEvents says why).
//
// The merge changes only its own entries. Every other key keeps its place and its exact bytes;
// a hook is ours only when it carries our server id (or, carrying none, sits at our
// exact address); and another tool's telemetry endpoint is never replaced unless the developer
// asks for it. What it changed is returned, so --remove can take out exactly that.
//
// Two rules the merge keeps by construction: no policy (no permissions block, no matcher, no
// version pin is ever written — what a person may do is not this instrument's business) and no
// content (the env pins every OTEL_LOG_* content flag to 0, so nothing to scrub arrives at the
// server in the first place).
package claude

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/app/enroll"
	"github.com/amanachenko/cardo-flash/internal/ingest"
)

// hookTimeout is the seconds Claude Code waits for a hook's HTTP answer before it shows a socket
// error under the prompt (the bundle's timeout: 1). The server answers well inside it.
const hookTimeout = 1

// envKeys are the telemetry env keys this package owns. Everything else in the env block —
// and every other key in settings.json — belongs to the developer and is preserved untouched.
//
// The values are the managed-settings bundle's: otlp over http/protobuf, delta metrics, session ids and versions included, the account uuid
// not, and every content flag at 0. Only the endpoint is ours to choose.
var envKeys = map[string]string{
	"CLAUDE_CODE_ENABLE_TELEMETRY":                      "1",
	"OTEL_METRICS_EXPORTER":                             "otlp",
	"OTEL_LOGS_EXPORTER":                                "otlp",
	"OTEL_EXPORTER_OTLP_PROTOCOL":                       "http/protobuf",
	"OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE": "delta",
	"OTEL_METRICS_INCLUDE_SESSION_ID":                   "true",
	"OTEL_METRICS_INCLUDE_VERSION":                      "true",
	"OTEL_METRICS_INCLUDE_ACCOUNT_UUID":                 "false",
	"OTEL_METRICS_INCLUDE_REPOSITORY":                   "false", // a repository URL is a path; the server would drop it
	"OTEL_RESOURCE_ATTRIBUTES":                          "cardo.cohort=unassigned",
	"OTEL_LOG_USER_PROMPTS":                             "0",
	"OTEL_LOG_ASSISTANT_RESPONSES":                      "0",
	"OTEL_LOG_TOOL_DETAILS":                             "0",
	"OTEL_LOG_TOOL_CONTENT":                             "0",
	"OTEL_LOG_RAW_API_BODIES":                           "0",
	"OTEL_LOG_MANAGED_SETTINGS":                         "0",
}

// envEndpointKey is the one env key whose value is the server's own URL.
const envEndpointKey = "OTEL_EXPORTER_OTLP_ENDPOINT"

// envHeadersKey carries the ingest bearer header for OTLP. It is ours only when an ingest token
// was written; on remove it is stripped with the rest of the block.
const envHeadersKey = "OTEL_EXPORTER_OTLP_HEADERS"

// TelemetryEnv is the env block for one server: the shipped flags with the endpoint pointed at
// serverURL. The SDK appends /v1/logs and /v1/metrics to the endpoint itself (OTLP/HTTP), which
// are the server's routes on its one port.
func TelemetryEnv(serverURL string, ingestToken ...string) map[string]string {
	env := make(map[string]string, len(envKeys)+2)
	for k, v := range envKeys {
		env[k] = v
	}
	env[envEndpointKey] = serverURL
	if len(ingestToken) > 0 && strings.TrimSpace(ingestToken[0]) != "" {
		env[envHeadersKey] = "Authorization=Bearer " + strings.TrimSpace(ingestToken[0])
	}
	return env
}

// routeKeys are the env keys that decide where Claude Code's telemetry goes and what it sends
// along. A value here that enroll did not write belongs to another tool: enroll refuses to
// replace it unless told to (--replace-otel), because the other tool would silently stop
// receiving, and its headers (often a secret) would travel to this server.
var routeKeys = []string{
	envEndpointKey,
	envHeadersKey,
	"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT",
	"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT",
	"OTEL_EXPORTER_OTLP_LOGS_HEADERS",
	"OTEL_EXPORTER_OTLP_METRICS_HEADERS",
}

// sidParam is the hook URL's server-id parameter: it marks a hook as one server's own.
const sidParam = "sid"

// HookURL is the address every hook posts to: the server's /v1/hooks, with its server id (so a
// later enroll or remove can tell this hook from any other) and, when there is one, the ingest
// token as ?k=. Recent Claude Code versions can also send headers on an HTTP hook, which would
// keep the token out of a proxy's access log; enroll does not use them yet, because the oldest
// version that sends them is not known, and a version that ignored them would have its hooks
// refused.
func HookURL(serverURL, serverID, ingestToken string) string {
	u := strings.TrimRight(serverURL, "/") + "/v1/hooks"
	q := url.Values{}
	if serverID != "" {
		q.Set(sidParam, serverID)
	}
	if tok := strings.TrimSpace(ingestToken); tok != "" {
		q.Set("k", tok)
	}
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

type httpHook struct {
	Type    string `json:"type"`
	URL     string `json:"url"`
	Timeout int    `json:"timeout"`
}

type hookGroup struct {
	Hooks []httpHook `json:"hooks"`
}

// ourGroup is the one hook group written for each event: one HTTP hook, a 1 s timeout, no
// matcher and no policy.
func ourGroup(serverURL, serverID, ingestToken string) json.RawMessage {
	return encode(hookGroup{Hooks: []httpHook{{Type: "http", URL: HookURL(serverURL, serverID, ingestToken), Timeout: hookTimeout}}})
}

// isOurs reports whether a hook group is one of the owners': exactly one HTTP hook at /v1/hooks
// whose sid names an owner, or, with no sid (an enrollment from before hooks carried one), whose
// address is exactly an owner's /v1/hooks. Any other hook belongs to someone else.
func isOurs(group json.RawMessage, owners []enroll.Owner) bool {
	var g struct {
		Hooks []struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		} `json:"hooks"`
	}
	if json.Unmarshal(group, &g) != nil || len(g.Hooks) != 1 || g.Hooks[0].Type != "http" {
		return false
	}
	u, err := url.Parse(g.Hooks[0].URL)
	if err != nil || !strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/v1/hooks") {
		return false
	}
	if sid := u.Query().Get(sidParam); sid != "" {
		for _, o := range owners {
			if o.ServerID != "" && o.ServerID == sid {
				return true
			}
		}
		return false
	}
	base := u.Scheme + "://" + u.Host + strings.TrimRight(u.Path, "/")
	for _, o := range owners {
		if strings.TrimRight(o.ServerURL, "/")+"/v1/hooks" == base {
			return true
		}
	}
	return false
}

// hashValue is how the record remembers a value enroll wrote without keeping it: the ingest
// token is in the headers value, and the record must not be a second copy of it.
func hashValue(raw json.RawMessage) string {
	var c bytes.Buffer
	if json.Compact(&c, raw) != nil {
		c.Reset()
		c.Write(raw)
	}
	sum := sha256.Sum256(c.Bytes())
	return hex.EncodeToString(sum[:])
}

func compactCopy(raw json.RawMessage) json.RawMessage {
	var c bytes.Buffer
	if json.Compact(&c, raw) != nil {
		return append(json.RawMessage(nil), raw...)
	}
	return c.Bytes()
}

// ledger decides, key by key, whether a value in the env block is ours: one the previous
// enrollment wrote (its hash is in prior), or, for an enrollment from before the record existed
// (legacy), the value an owner's enrollment writes.
type ledger struct {
	prior  map[string]enroll.EnvChange
	owners []enroll.Owner
	legacy bool
	env    *object
}

func (l ledger) ours(key string, cur json.RawMessage) bool {
	if ch, ok := l.prior[key]; ok {
		return ch.Wrote != "" && ch.Wrote == hashValue(cur)
	}
	return l.legacy && l.legacyOurs(key, cur)
}

// legacyOurs: with no record, a value is ours when it is exactly what an owner's enrollment
// writes. The headers carry a token the record never kept, so they count as ours only beside an
// endpoint that is an owner's.
func (l ledger) legacyOurs(key string, cur json.RawMessage) bool {
	s := asString(cur)
	ownerEndpoint := func(v string) bool {
		for _, o := range l.owners {
			if v == o.ServerURL || v == strings.TrimRight(o.ServerURL, "/") {
				return true
			}
		}
		return false
	}
	switch key {
	case envEndpointKey:
		return ownerEndpoint(s)
	case envHeadersKey:
		ep, ok := l.env.get(envEndpointKey)
		return ok && ownerEndpoint(asString(ep)) && strings.HasPrefix(s, "Authorization=Bearer ")
	}
	want, ok := envKeys[key]
	return ok && s == want
}

// change records one key enroll writes (wrote) or removes (wrote nil). Before is what the key
// held before the first enrollment: carried over while the key still holds what the previous
// enrollment did, and otherwise the value it holds now.
func (l ledger) change(key string, wrote json.RawMessage) enroll.EnvChange {
	ch := enroll.EnvChange{}
	if wrote != nil {
		ch.Wrote = hashValue(wrote)
	}
	cur, present := l.env.get(key)
	if p, ok := l.prior[key]; ok {
		if (present && p.Wrote != "" && hashValue(cur) == p.Wrote) || (!present && p.Wrote == "") {
			ch.Before = p.Before
			return ch
		}
	} else if l.legacy && present && l.legacyOurs(key, cur) {
		return ch
	}
	if present {
		ch.Before = compactCopy(cur)
	}
	return ch
}

// Merge folds the telemetry env and the eight hooks for t's server into a settings.json
// document and returns the result with a record of every env key it changed. Every key it does
// not own keeps its place and its bytes; a hook group of an owner (this server, or the one this
// machine was enrolled to before) is replaced, under an event no longer registered too, any other
// is kept; a telemetry route another tool
// set is refused unless t.ReplaceOTel.
func Merge(existing []byte, t enroll.SettingsTarget) ([]byte, map[string]enroll.EnvChange, error) {
	doc, err := parseObject(existing)
	if err != nil {
		return nil, nil, fmt.Errorf("parse settings.json: %w", err)
	}
	env, err := subObject(doc, "env")
	if err != nil {
		return nil, nil, err
	}
	hooks, err := subObject(doc, "hooks")
	if err != nil {
		return nil, nil, err
	}
	l := ledger{prior: t.Prior, owners: t.Owners, legacy: t.Legacy, env: env}
	want := TelemetryEnv(t.ServerURL, t.IngestToken)

	// A route that already holds exactly what this enrollment writes (the endpoint set to this
	// server by hand) is no conflict; --remove then puts that same value back.
	for _, k := range routeKeys {
		cur, ok := env.get(k)
		if !ok || l.ours(k, cur) || t.ReplaceOTel {
			continue
		}
		if w, writes := want[k]; writes && asString(cur) == w {
			continue
		}
		shown := asString(cur)
		if strings.HasSuffix(k, "_HEADERS") {
			shown = "a value (not shown: headers often carry a secret)"
		}
		return nil, nil, &enroll.OtherTelemetryError{Key: k, Value: shown}
	}

	record := map[string]enroll.EnvChange{}
	keys := make([]string, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// Remove first: a route key enroll does not write (a per-signal endpoint, or headers when
	// there is no ingest token) would override or leak past the one it does write.
	for _, k := range routeKeys {
		if _, writes := want[k]; writes || !env.has(k) {
			continue
		}
		record[k] = l.change(k, nil)
		env.del(k)
	}
	for _, k := range keys {
		v := encode(want[k])
		record[k] = l.change(k, v)
		env.set(k, v)
	}
	// A key the previous enrollment removed and that is still absent stays on the record, so
	// --remove can still put it back.
	for k, p := range t.Prior {
		if _, done := record[k]; !done && p.Wrote == "" && !env.has(k) {
			record[k] = p
		}
	}
	doc.setObject("env", env)

	ours := ourGroup(t.ServerURL, t.ServerID, t.IngestToken)
	if err := dropOurHooks(hooks, t.Owners); err != nil {
		return nil, nil, err
	}
	for _, event := range ingest.HookEvents() {
		groups, err := hookGroups(hooks, event)
		if err != nil {
			return nil, nil, err
		}
		hooks.set(event, encodeList(append(groups, ours)))
	}
	doc.setObject("hooks", hooks)

	out, err := doc.render(indentOf(existing), map[string]bool{"env": true, "hooks": true}, bytes.Contains(existing, []byte("\r\n")))
	if err != nil {
		return nil, nil, err
	}
	return out, record, nil
}

// subObject reads doc[key] as an object; absent is empty, and anything but an object stops the
// merge rather than overwrite something that is not ours to understand.
func subObject(doc *object, key string) (*object, error) {
	raw, ok := doc.get(key)
	if !ok {
		return newObject(), nil
	}
	o, err := parseObject(raw)
	if err != nil {
		return nil, fmt.Errorf("settings.json: %q is not an object; nothing was written", key)
	}
	return o, nil
}

func hookGroups(hooks *object, event string) ([]json.RawMessage, error) {
	raw, ok := hooks.get(event)
	if !ok {
		return nil, nil
	}
	var groups []json.RawMessage
	if err := json.Unmarshal(raw, &groups); err != nil {
		return nil, fmt.Errorf("settings.json: hooks.%s is not a list; nothing was written", event)
	}
	return groups, nil
}

// dropOurHooks removes the owners' hook groups from every event, and the event itself when
// nothing else is left in it.
func dropOurHooks(hooks *object, owners []enroll.Owner) error {
	for _, event := range append([]string(nil), hooks.keys...) {
		groups, err := hookGroups(hooks, event)
		if err != nil {
			return err
		}
		kept := groups[:0:0]
		for _, g := range groups {
			if !isOurs(g, owners) {
				kept = append(kept, g)
			}
		}
		if len(kept) == len(groups) {
			continue
		}
		if len(kept) == 0 {
			hooks.del(event)
			continue
		}
		hooks.set(event, encodeList(kept))
	}
	return nil
}

func encodeList(items []json.RawMessage) json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('[')
	for i, it := range items {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(it)
	}
	b.WriteByte(']')
	return b.Bytes()
}

// Check runs the merge in memory and reports what would stop it: a settings file that is not
// JSON, or another tool's telemetry route. Enroll calls it before the invite is spent.
func Check(path string, t enroll.SettingsTarget) error {
	before, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", path, err)
	}
	_, _, err = Merge(before, t)
	return err
}

// Write merges into the settings file at path and writes it back 0600. On a machine's first
// enrollment (t.First) the pre-merge file is kept as <path>.cardo-flash.bak, never overwritten:
// the developer's settings as they were before they enrolled. A missing settings.json is created,
// and then there is nothing to back up. A later enrollment never takes the backup, even when
// there is none: the file it would copy already holds our entries and the ingest token.
func Write(path string, t enroll.SettingsTarget) (before, after []byte, record map[string]enroll.EnvChange, err error) {
	before, err = os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, nil, nil, fmt.Errorf("read %s: %w", path, err)
	}
	after, record, err = Merge(before, t)
	if err != nil {
		return nil, nil, nil, err
	}
	backup := path + ".cardo-flash.bak"
	if _, statErr := os.Stat(backup); t.First && os.IsNotExist(statErr) && len(before) > 0 {
		if err := os.WriteFile(backup, before, 0o600); err != nil {
			return nil, nil, nil, fmt.Errorf("write backup %s: %w", backup, err)
		}
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, nil, nil, fmt.Errorf("create %s: %w", dir, err)
		}
	}
	if err := writeSettings(path, after); err != nil {
		return nil, nil, nil, err
	}
	return before, after, record, nil
}

// writeSettings writes 0600 whatever mode an earlier editor or umask left: the file names the
// server and carries the ingest token.
// writeSettings replaces the file in one step: the new bytes go to a temporary file beside it, are
// flushed to disk and renamed over the old one, so a crash or a full disk leaves the old file or
// the new one, never half of one. A settings.json that is a link (a dotfiles checkout) stays a
// link: the file it points to is the one replaced.
func writeSettings(path string, b []byte) error {
	target := path
	if real, err := filepath.EvalSymlinks(path); err == nil {
		target = real
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".settings-*.tmp")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	name := tmp.Name()
	defer os.Remove(name) // nothing left to remove once the rename succeeded
	_, werr := tmp.Write(b)
	if werr == nil {
		werr = tmp.Sync()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(name, 0o600)
	}
	if werr != nil {
		return fmt.Errorf("write %s: %w", path, werr)
	}
	if err := os.Rename(name, target); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
