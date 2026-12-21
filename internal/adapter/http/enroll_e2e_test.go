package httpd

// The acceptance-shaped flow: real handlers, real use case, real SQLite store, the real enrollment
// HTTP client and the real settings adapter - the exact pair cmd wires on a developer machine. One
// unrelated settings.json and a temp home; every assertion here is an acceptance line for
// enrollment (SPEC.md).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	adapterclaude "github.com/amanachenko/cardo-flash/internal/adapter/claude"
	"github.com/amanachenko/cardo-flash/internal/adapter/sqlite"
	"github.com/amanachenko/cardo-flash/internal/app/enroll"
	"github.com/amanachenko/cardo-flash/internal/platform"
	"github.com/amanachenko/cardo-flash/internal/platform/pseudonym"
)

// e2eServer is one owner's server: a real store behind the real handler set.
type e2eServer struct {
	ts     *httptest.Server
	cfg    platform.Config
	store  *sqlite.Store
	dbPath string
}

func startServer(t *testing.T, id string) *e2eServer {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "cardo-flash.db")
	store, err := sqlite.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	salt := strings.Repeat("ab12", 8)
	hasher, err := pseudonym.New(salt, "v1")
	if err != nil {
		t.Fatal(err)
	}
	cfg := platform.Config{ServerID: id, AdminToken: "admin-" + id, IngestToken: "ingest-" + id, SaltVersion: "v1", ReleaseURL: "file://" + dir}
	s := New(store, nil, cfg, "0.2.0")
	RegisterEnroll(s.Mux(), enroll.New(store, platform.Clock{}, hasher, id), cfg, "0.2.0", store, store, store)
	return &e2eServer{ts: httptest.NewServer(s.Handler()), cfg: cfg, store: store, dbPath: dbPath}
}

// invite mints one one-time invite, as the admin does in Settings, and returns its raw value.
func (s *e2eServer) invite(t *testing.T) string {
	t.Helper()
	raw, _, err := s.store.MintEnrollInvite(context.Background(), "test", time.Hour)
	if err != nil {
		t.Fatalf("mint invite: %v", err)
	}
	return raw
}

// devMachine is one developer machine: the settings file, the binding path, the enroll command.
type devMachine struct {
	client       *enroll.Client
	settingsPath string
	statePath    string
}

func newDevMachine(t *testing.T) *devMachine {
	t.Helper()
	home := t.TempDir()
	settings := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	return &devMachine{
		client: &enroll.Client{
			API:          nil, // filled per enrollment: one enrollment client per server
			Settings:     adapterclaude.SettingsFile{Path: settings},
			Clock:        platform.Clock{},
			StatePath:    filepath.Join(home, ".cardo-flash", "client.json"),
			SettingsPath: settings,
		},
		settingsPath: settings,
		statePath:    filepath.Join(home, ".cardo-flash", "client.json"),
	}
}

// unrelatedSettings is a real developer's file: keys the instrument must never touch.
const unrelatedSettings = `{
  "model": "opus",
  "permissions": {"allow": ["Bash(make test)"]},
  "env": {"THEIR_OWN_KEY": "theirs"},
  "hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": "their-hook.sh"}]}]}
}
`

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func readSettings(t *testing.T, path string) (map[string]any, []byte) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	doc := map[string]any{}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse settings: %v", err)
	}
	return doc, raw
}

// serverHookGroups counts the cardo-flash hook groups per event and reports where they point.
func serverHookGroups(t *testing.T, doc map[string]any) (events, groups int, urls []string) {
	t.Helper()
	hooks, _ := doc["hooks"].(map[string]any)
	for _, v := range hooks {
		list, _ := v.([]any)
		for _, g := range list {
			gm, _ := g.(map[string]any)
			inner, _ := gm["hooks"].([]any)
			for _, h := range inner {
				hm, _ := h.(map[string]any)
				if hm["type"] == "http" {
					if u, _ := hm["url"].(string); strings.Contains(u, "/v1/hooks") {
						events++
						urls = append(urls, u)
						if hm["timeout"] != float64(1) {
							t.Errorf("hook timeout = %v, want 1", hm["timeout"])
						}
					}
				}
			}
		}
		groups += len(list)
	}
	return events, groups, urls
}

func TestEnrollEndToEnd(t *testing.T) {
	srv := startServer(t, "srv-1")
	inv := srv.invite(t)
	machine := newDevMachine(t)
	if err := os.WriteFile(machine.settingsPath, []byte(unrelatedSettings), 0o600); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(machine.settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	originalSHA := sha256Hex(original)

	machine.client.API = NewEnrollClient(srv.ts.URL)
	rep, err := machine.client.Enroll(context.Background(), enroll.Options{
		ServerURL:  srv.ts.URL,
		ServerID:   "srv-1",
		Token:      inv,
		Email:      "dev.person@example.org",
		AppVersion: "0.2.0",
	})
	if err != nil {
		t.Fatalf("Enroll: %v", err)
	}

	// The diff shows only env and hooks - every pre-existing key survives untouched.
	if strings.Join(rep.ChangedKeys, ",") != "env,hooks" {
		t.Fatalf("changed keys = %v, want exactly [env hooks]", rep.ChangedKeys)
	}
	doc, raw := readSettings(t, machine.settingsPath)
	if doc["model"] != "opus" {
		t.Errorf("model = %v, want opus (untouched)", doc["model"])
	}
	perms, _ := doc["permissions"].(map[string]any)
	if perms == nil {
		t.Error("permissions block lost")
	}
	env, _ := doc["env"].(map[string]any)
	if env["THEIR_OWN_KEY"] != "theirs" {
		t.Errorf("developer's env key lost: %v", env)
	}
	if env["OTEL_EXPORTER_OTLP_ENDPOINT"] != srv.ts.URL {
		t.Errorf("OTLP endpoint = %v, want %s", env["OTEL_EXPORTER_OTLP_ENDPOINT"], srv.ts.URL)
	}
	// The developer's own hook group survives alongside exactly one of ours per event: eight
	// events. PermissionRequest is never one of them, since its answer could approve a call.
	events, groups, urls := serverHookGroups(t, doc)
	if events != 8 {
		t.Errorf("our hook events = %d, want the 8", events)
	}
	if _, ok := doc["hooks"].(map[string]any)["PermissionRequest"]; ok {
		t.Error("PermissionRequest is registered: its answer could approve a tool call")
	}
	// The ingest token came in the answer to the enrollment POST, not from the script.
	for _, u := range urls {
		if u != srv.ts.URL+"/v1/hooks?k=ingest-srv-1&sid=srv-1" {
			t.Errorf("hook url = %q, want %s/v1/hooks?k=ingest-srv-1&sid=srv-1", u, srv.ts.URL)
		}
	}
	if env["OTEL_EXPORTER_OTLP_HEADERS"] != "Authorization=Bearer ingest-srv-1" {
		t.Errorf("OTLP headers = %v, want the ingest token from the enrollment answer", env["OTEL_EXPORTER_OTLP_HEADERS"])
	}
	if groups < 9 {
		t.Errorf("hook groups = %d, want 8 of ours plus the developer's", groups)
	}
	theirsKept := false
	start, _ := doc["hooks"].(map[string]any)
	for _, v := range start["SessionStart"].([]any) {
		enc, _ := json.Marshal(v)
		if strings.Contains(string(enc), "their-hook.sh") {
			theirsKept = true
		}
	}
	if !theirsKept {
		t.Error("the developer's own hook group was dropped")
	}

	// No email anywhere in what the machine wrote.
	for _, secret := range []string{"dev.person@example.org", inv} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("settings.json contains %q", secret)
		}
		if b, err := os.ReadFile(machine.statePath); err == nil && strings.Contains(string(b), secret) {
			t.Errorf("client.json contains %q", secret)
		}
	}

	// The one command's URL surface: /enroll.sh with the token embeds this server.
	scr, err := machine.client.API.(*EnrollClient).Health(context.Background()) // smoke: the gate answered
	if err != nil || !scr.OK || scr.ServerID != "srv-1" {
		t.Fatalf("health gate = %+v, %v", scr, err)
	}

	// ---- second server refused without --switch ----------------------------------------
	srv2 := startServer(t, "srv-2")
	inv2 := srv2.invite(t) // the refusal below happens before the invite is spent
	machine.client.API = NewEnrollClient(srv2.ts.URL)
	_, err = machine.client.Enroll(context.Background(), enroll.Options{
		ServerURL: srv2.ts.URL, ServerID: "srv-2", Token: inv2,
		Email: "dev.person@example.org", AppVersion: "0.2.0",
	})
	if err == nil || !strings.Contains(err.Error(), "--switch") {
		t.Fatalf("second server error = %v, want a refusal naming --switch", err)
	}
	_, rawAfter := readSettings(t, machine.settingsPath)
	if sha256Hex(rawAfter) != sha256Hex(raw) {
		t.Error("the refused second enrollment changed settings.json")
	}

	// ---- --switch leaves exactly one server block ---------------------------------------
	rep2, err := machine.client.Enroll(context.Background(), enroll.Options{
		ServerURL: srv2.ts.URL, ServerID: "srv-2", Token: inv2,
		Email: "dev.person@example.org", AppVersion: "0.2.0", Switch: true,
	})
	if err != nil {
		t.Fatalf("switch: %v", err)
	}
	if rep2.SwitchedFrom != srv.ts.URL {
		t.Errorf("SwitchedFrom = %q, want %q", rep2.SwitchedFrom, srv.ts.URL)
	}
	doc2, _ := readSettings(t, machine.settingsPath)
	events2, _, urls2 := serverHookGroups(t, doc2)
	if events2 != 8 {
		t.Errorf("our hook events after switch = %d, want 8", events2)
	}
	for _, u := range urls2 {
		if u != srv2.ts.URL+"/v1/hooks?k=ingest-srv-2&sid=srv-2" {
			t.Errorf("after --switch a hook still points at %q; exactly one server block must remain", u)
		}
	}
	env2, _ := doc2["env"].(map[string]any)
	if env2["OTEL_EXPORTER_OTLP_ENDPOINT"] != srv2.ts.URL {
		t.Errorf("endpoint after switch = %v, want %s", env2["OTEL_EXPORTER_OTLP_ENDPOINT"], srv2.ts.URL)
	}

	// ---- --remove gives back the original bytes: nothing else changed since -------------
	if _, err := machine.client.Remove(context.Background()); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	final, err := os.ReadFile(machine.settingsPath)
	if err != nil {
		t.Fatalf("settings.json gone after --remove: %v", err)
	}
	if got := sha256Hex(final); got != originalSHA {
		t.Errorf("after --remove sha256 = %s, want the original %s (byte-for-byte)", got, originalSHA)
	}
	if _, err := os.Stat(machine.statePath); !os.IsNotExist(err) {
		t.Error("client.json survived --remove")
	}
	if _, err := os.Stat(machine.settingsPath + ".cardo-flash.bak"); !os.IsNotExist(err) {
		t.Error("the backup file survived --remove")
	}
}

func TestServerDownOrWrongWritesNothing(t *testing.T) {
	machine := newDevMachine(t)
	if err := os.WriteFile(machine.settingsPath, []byte(unrelatedSettings), 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(machine.settingsPath)
	beforeSHA := sha256Hex(before)

	dead := httptest.NewServer(nil)
	deadURL := dead.URL
	dead.Close() // a URL that refuses connections

	srv := startServer(t, "srv-1")
	inv := srv.invite(t)

	for name, api := range map[string]*EnrollClient{
		"server down":  NewEnrollClient(deadURL),
		"wrong server": NewEnrollClient(srv.ts.URL),
	} {
		machine.client.API = api
		opts := enroll.Options{ServerURL: "http://example.invalid:8080", ServerID: "srv-1", Token: inv, Email: "dev.person@example.org"}
		if name == "wrong server" {
			opts.ServerURL = srv.ts.URL
			opts.ServerID = "not-the-id"
		}
		_, err := machine.client.Enroll(context.Background(), opts)
		if err == nil {
			t.Fatalf("%s: Enroll succeeded", name)
		}
		if _, statErr := os.Stat(machine.statePath); !os.IsNotExist(statErr) {
			t.Errorf("%s: client.json written despite the refusal", name)
		}
		now, _ := os.ReadFile(machine.settingsPath)
		if sha256Hex(now) != beforeSHA {
			t.Errorf("%s: settings.json changed despite the refusal", name)
		}
		if _, statErr := os.Stat(machine.settingsPath + ".cardo-flash.bak"); !os.IsNotExist(statErr) {
			t.Errorf("%s: a backup appeared despite the refusal", name)
		}
	}
}

// A machine with no settings file: the first enrollment creates it, and enrolling again (a new
// invite after the admin changed the permission hook, say) must not save that file, the ingest
// token included, as the developer's "settings from before enrolling". --remove then puts the
// machine back as it was: no settings file, and no copy of the token anywhere.
func TestEnrollingTwiceOnAFreshMachineLeavesNoBackup(t *testing.T) {
	srv := startServer(t, "srv-1")
	machine := newDevMachine(t)
	machine.client.API = NewEnrollClient(srv.ts.URL)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, err := machine.client.Enroll(ctx, enroll.Options{ServerURL: srv.ts.URL, ServerID: "srv-1",
			Token: srv.invite(t), Email: "dev.person@example.org", AppVersion: "0.2.0"}); err != nil {
			t.Fatalf("enroll %d: %v", i+1, err)
		}
		if b, err := os.ReadFile(machine.settingsPath + ".cardo-flash.bak"); err == nil {
			t.Fatalf("enroll %d wrote a backup of a file enrollment made:\n%s", i+1, b)
		}
	}
	if _, err := machine.client.Remove(ctx); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if b, err := os.ReadFile(machine.settingsPath); !os.IsNotExist(err) {
		t.Errorf("--remove left the settings file enrollment created (err %v):\n%s", err, b)
	}
	if _, err := os.Stat(machine.settingsPath + ".cardo-flash.bak"); !os.IsNotExist(err) {
		t.Error("a backup file is left after --remove")
	}
}
