package claude

// What enroll writes into ~/.claude/settings.json, pinned: the shipped telemetry env with every
// content flag at 0, the eight HTTP hooks at 1 s carrying the server id, every key it does not
// own left in place with its own bytes, another tool's telemetry never replaced unless asked, and
// no policy and no version pin anywhere in what this package writes.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/enroll"
	"github.com/amanachenko/cardo-flash/internal/ingest"
)

// target is a first enrollment to one server.
func target(server, id string) enroll.SettingsTarget {
	return enroll.SettingsTarget{ServerURL: server, ServerID: id, Owners: []enroll.Owner{{ServerURL: server, ServerID: id}}, Prior: map[string]enroll.EnvChange{}, First: true}
}

func mustMerge(t *testing.T, existing []byte, tg enroll.SettingsTarget) ([]byte, map[string]enroll.EnvChange) {
	t.Helper()
	out, rec, err := Merge(existing, tg)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	return out, rec
}

func decode(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, b)
	}
	return doc
}

func TestMergeWritesEnvAndEightHooks(t *testing.T) {
	merged, _ := mustMerge(t, nil, target("https://cardo.example.com", "srv-1"))
	doc := decode(t, merged)

	env, _ := doc["env"].(map[string]any)
	if env["OTEL_EXPORTER_OTLP_ENDPOINT"] != "https://cardo.example.com" {
		t.Errorf("endpoint = %v, want the server URL", env["OTEL_EXPORTER_OTLP_ENDPOINT"])
	}
	if env["OTEL_EXPORTER_OTLP_PROTOCOL"] != "http/protobuf" {
		t.Errorf("protocol = %v, want http/protobuf", env["OTEL_EXPORTER_OTLP_PROTOCOL"])
	}
	for _, flag := range []string{
		"OTEL_LOG_USER_PROMPTS", "OTEL_LOG_ASSISTANT_RESPONSES", "OTEL_LOG_TOOL_DETAILS",
		"OTEL_LOG_TOOL_CONTENT", "OTEL_LOG_RAW_API_BODIES", "OTEL_LOG_MANAGED_SETTINGS",
	} {
		if env[flag] != "0" {
			t.Errorf("content flag %s = %v, want 0", flag, env[flag])
		}
	}

	hooks, _ := doc["hooks"].(map[string]any)
	if len(hooks) != len(ingest.HookEvents()) {
		t.Errorf("hooks registers %d events, want the shipped %d", len(hooks), len(ingest.HookEvents()))
	}
	if _, ok := hooks["PermissionRequest"]; ok {
		t.Error("PermissionRequest is registered: its answer could approve a tool call")
	}
	for _, event := range ingest.HookEvents() {
		groups, _ := hooks[event].([]any)
		if len(groups) != 1 {
			t.Fatalf("event %s has %d hook groups, want exactly ours", event, len(groups))
		}
		h := groups[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
		if h["type"] != "http" || h["url"] != "https://cardo.example.com/v1/hooks?sid=srv-1" || h["timeout"] != float64(1) {
			t.Errorf("event %s hook = %+v, want http to /v1/hooks?sid=srv-1 at 1s", event, h)
		}
	}
	if strings.Contains(string(merged), `&`) {
		t.Error("a hook URL was HTML-escaped")
	}
}

// The developer's file as they formatted it: key order, inline arrays, a key after hooks, a hook
// of another tool at a /v1/hooks path, and another cardo-flash server's hook.
const developerSettings = `{
  "model": "opus",
  "permissions": { "allow": ["Bash(make test)", "Bash(ls)"] },
  "env": {"THEIR_FLAG": "keep-me", "OTEL_LOG_USER_PROMPTS": "1"},
  "hooks": {
    "UserPromptSubmit": [{"hooks": [{"type": "command", "command": "their-hook.sh"}]}],
    "SessionEnd": [
      {"hooks": [{"type": "http", "url": "https://other-tool.example/v1/hooks", "timeout": 5}]},
      {"hooks": [{"type": "http", "url": "https://elsewhere.example/v1/hooks?sid=srv-other", "timeout": 1}]}
    ]
  },
  "statusLine": {"type": "command",   "command": "status.sh"}
}
`

func TestMergeKeepsEverythingElseInPlace(t *testing.T) {
	merged, _ := mustMerge(t, []byte(developerSettings), target("https://cardo.example.com", "srv-1"))
	out := string(merged)

	// Keys it does not own keep their bytes, spacing included, and their order.
	for _, verbatim := range []string{
		`"permissions": { "allow": ["Bash(make test)", "Bash(ls)"] }`,
		`"statusLine": {"type": "command",   "command": "status.sh"}`,
		`"model": "opus"`,
	} {
		if !strings.Contains(out, verbatim) {
			t.Errorf("an untouched key changed; want %s in\n%s", verbatim, out)
		}
	}
	last := -1
	for _, key := range []string{`"model"`, `"permissions"`, `"env"`, `"hooks"`, `"statusLine"`} {
		i := strings.Index(out, key)
		if i < last {
			t.Errorf("key %s moved: the file was re-sorted\n%s", key, out)
		}
		last = i
	}

	doc := decode(t, merged)
	env := doc["env"].(map[string]any)
	if env["THEIR_FLAG"] != "keep-me" {
		t.Errorf("an unrelated env key was lost: %v", env["THEIR_FLAG"])
	}
	if env["OTEL_LOG_USER_PROMPTS"] != "0" {
		t.Errorf("our content flag was not set to 0: %v", env["OTEL_LOG_USER_PROMPTS"])
	}
	hooks := doc["hooks"].(map[string]any)
	// Enroll does not register the prompt hook, so the developer's own stays there alone.
	if len(hooks["UserPromptSubmit"].([]any)) != 1 {
		t.Errorf("UserPromptSubmit = %v, want only their hook", hooks["UserPromptSubmit"])
	}
	end := string(mustJSON(t, hooks["SessionEnd"]))
	for _, kept := range []string{"other-tool.example", "sid=srv-other", "sid=srv-1"} {
		if !strings.Contains(end, kept) {
			t.Errorf("SessionEnd lacks %s: another tool's or server's hook was taken over, or ours is missing: %s", kept, end)
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMergeKeepsTheFilesIndentAndLineEndings(t *testing.T) {
	tabbed := "{\r\n\t\"model\": \"opus\"\r\n}\r\n"
	merged, _ := mustMerge(t, []byte(tabbed), target("https://cardo.example.com", "srv-1"))
	if !strings.Contains(string(merged), "\r\n\t\"model\": \"opus\",\r\n\t\"env\": {\r\n\t\t") {
		t.Errorf("indent or line endings changed:\n%q", merged)
	}
	if strings.Contains(strings.ReplaceAll(string(merged), "\r\n", ""), "\n") {
		t.Error("a bare LF in a CRLF file")
	}
}

func TestMergeIsIdempotentAndSwitchesServers(t *testing.T) {
	once, rec := mustMerge(t, nil, target("https://a.example", "srv-a"))
	again := target("https://a.example", "srv-a")
	again.Prior = rec
	twice, _ := mustMerge(t, once, again)
	if string(once) != string(twice) {
		t.Errorf("a second enroll duplicated or reshuffled the block:\n%s\n---\n%s", once, twice)
	}

	sw := target("https://b.example", "srv-b")
	sw.Owners = append(sw.Owners, enroll.Owner{ServerURL: "https://a.example", ServerID: "srv-a"})
	sw.Prior = rec
	switched, _ := mustMerge(t, twice, sw)
	for event, v := range decode(t, switched)["hooks"].(map[string]any) {
		groups := v.([]any)
		if len(groups) != 1 {
			t.Errorf("event %s has %d groups after a switch; two servers must never coexist", event, len(groups))
		}
		h := groups[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
		if !strings.Contains(h["url"].(string), "b.example") {
			t.Errorf("event %s still points at the old server: %v", event, h["url"])
		}
	}
}

// A machine enrolled when the prompt, subagent-stop and settings-change hooks were still
// registered loses ours on the next enroll; another tool's hook under the same event stays.
func TestMergeTakesOutHooksNoLongerRegistered(t *testing.T) {
	old := []byte(`{
  "hooks": {
    "UserPromptSubmit": [
      {"hooks": [{"type": "command", "command": "their-hook.sh"}]},
      {"hooks": [{"type": "http", "url": "https://a.example/v1/hooks?sid=srv-a", "timeout": 1}]}
    ],
    "SubagentStop": [{"hooks": [{"type": "http", "url": "https://a.example/v1/hooks?sid=srv-a", "timeout": 1}]}],
    "ConfigChange": [{"hooks": [{"type": "http", "url": "https://a.example/v1/hooks?sid=srv-a", "timeout": 1}]}]
  }
}`)
	out, _ := mustMerge(t, old, target("https://a.example", "srv-a"))
	hooks := decode(t, out)["hooks"].(map[string]any)
	for _, gone := range []string{"SubagentStop", "ConfigChange"} {
		if _, ok := hooks[gone]; ok {
			t.Errorf("%s is still registered:\n%s", gone, out)
		}
	}
	prompt, _ := hooks["UserPromptSubmit"].([]any)
	if len(prompt) != 1 || !strings.Contains(string(mustJSON(t, prompt)), "their-hook.sh") {
		t.Errorf("UserPromptSubmit = %v, want only the developer's own hook", prompt)
	}
	if len(hooks) != len(ingest.HookEvents())+1 {
		t.Errorf("hooks has %d events, want our eight plus the developer's", len(hooks))
	}
}

// A machine whose settings hold our PermissionRequest hook (a release that could register it)
// loses it on the next merge: Claude Code acts on that hook's answer, so no cardo-flash hook may
// sit there. A developer's own PermissionRequest hook stays.
func TestMergeTakesOutAnEarlierPermissionHook(t *testing.T) {
	old := []byte(`{"hooks": {"PermissionRequest": [
  {"hooks": [{"type": "command", "command": "their-approver.sh"}]},
  {"hooks": [{"type": "http", "url": "https://a.example/v1/hooks?sid=srv-a", "timeout": 1}]}
]}}`)
	out, _ := mustMerge(t, old, target("https://a.example", "srv-a"))
	groups, _ := decode(t, out)["hooks"].(map[string]any)["PermissionRequest"].([]any)
	enc := string(mustJSON(t, groups))
	if len(groups) != 1 || !strings.Contains(enc, "their-approver.sh") || strings.Contains(enc, "/v1/hooks") {
		t.Errorf("PermissionRequest = %s, want only the developer's own group", enc)
	}
}

// A server that moved to a new address keeps its id: re-enrolling replaces the old hooks.
func TestMergeFindsItsHooksByServerID(t *testing.T) {
	old, rec := mustMerge(t, nil, target("https://old-name.example", "srv-1"))
	moved := target("https://new-name.example", "srv-1")
	moved.Owners = append(moved.Owners, enroll.Owner{ServerURL: "https://old-name.example", ServerID: "srv-1"})
	moved.Prior = rec
	out, _ := mustMerge(t, old, moved)
	if strings.Contains(string(out), "old-name.example") {
		t.Errorf("the old address survived:\n%s", out)
	}
}

func TestMergeRefusesAnotherToolsTelemetry(t *testing.T) {
	cases := map[string]string{
		"OTEL_EXPORTER_OTLP_ENDPOINT":         `"https://collector.example:4318"`,
		"OTEL_EXPORTER_OTLP_HEADERS":          `"x-api-key=SECRET-MARKER"`,
		"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT": `"https://metrics.example"`,
	}
	for key, val := range cases {
		existing := []byte(`{"env": {"` + key + `": ` + val + `}}`)
		_, _, err := Merge(existing, target("https://cardo.example.com", "srv-1"))
		var other *enroll.OtherTelemetryError
		if !errors.As(err, &other) || other.Key != key {
			t.Errorf("%s: err = %v, want a refusal naming the key", key, err)
			continue
		}
		if strings.Contains(err.Error(), "SECRET-MARKER") {
			t.Errorf("%s: the refusal prints a header value: %v", key, err)
		}
	}

	// The same endpoint this enrollment writes is no conflict.
	if _, _, err := Merge([]byte(`{"env": {"OTEL_EXPORTER_OTLP_ENDPOINT": "https://cardo.example.com"}}`), target("https://cardo.example.com", "srv-1")); err != nil {
		t.Errorf("the server's own address was refused: %v", err)
	}
}

func TestReplaceOTelRecordsWhatItReplaced(t *testing.T) {
	existing := []byte(`{"env": {"OTEL_EXPORTER_OTLP_ENDPOINT": "https://collector.example", "OTEL_EXPORTER_OTLP_HEADERS": "x-api-key=k", "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT": "https://logs.example"}}`)
	tg := target("https://cardo.example.com", "srv-1")
	tg.ReplaceOTel = true
	out, rec := mustMerge(t, existing, tg)
	env := decode(t, out)["env"].(map[string]any)
	if env["OTEL_EXPORTER_OTLP_ENDPOINT"] != "https://cardo.example.com" {
		t.Errorf("endpoint = %v, want this server", env["OTEL_EXPORTER_OTLP_ENDPOINT"])
	}
	// No ingest token here: the other tool's headers must not travel to this server, and a
	// per-signal endpoint would override ours.
	for _, k := range []string{"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"} {
		if _, ok := env[k]; ok {
			t.Errorf("%s survived --replace-otel", k)
		}
		if rec[k].Wrote != "" || rec[k].Before == nil {
			t.Errorf("record[%s] = %+v, want a removal with the old value", k, rec[k])
		}
	}
	if string(rec["OTEL_EXPORTER_OTLP_ENDPOINT"].Before) != `"https://collector.example"` {
		t.Errorf("record of the endpoint = %+v, want the replaced value", rec["OTEL_EXPORTER_OTLP_ENDPOINT"])
	}
	if strings.Contains(string(mustJSON(t, rec)), "cardo.example.com") {
		t.Error("the record keeps a written value; it keeps only its hash")
	}
}

// TestMergeWritesNoPolicyAndNoVersionPin: the instrument observes; it never decides what a
// person may do and never pins their tools. The invariant is structural: the merge touches only
// env and hooks, and a hook group carries only type, url and timeout.
func TestMergeWritesNoPolicyAndNoVersionPin(t *testing.T) {
	merged, _ := mustMerge(t, nil, target("https://s.example", "srv-1"))
	doc := decode(t, merged)
	for key := range doc {
		switch key {
		case "env", "hooks":
		default:
			t.Errorf("Merge wrote a key it does not own: %q", key)
		}
	}
	for event, v := range doc["hooks"].(map[string]any) {
		for _, g := range v.([]any) {
			group := g.(map[string]any)
			for key := range group {
				if key != "hooks" {
					t.Errorf("event %s: hook group carries %q; only the hook list is ours", event, key)
				}
			}
			for _, h := range group["hooks"].([]any) {
				for key := range h.(map[string]any) {
					switch key {
					case "type", "url", "timeout":
					default:
						t.Errorf("event %s: hook carries %q; a policy or matcher is not ours to write", event, key)
					}
				}
			}
		}
	}
}

// A machine with no settings file has nothing to back up, and a later enrollment must not take
// the file it made, our entries and the ingest token included, for the developer's own settings.
func TestWriteNeverBacksUpAFileEnrollmentMade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	first := target("https://s.example", "srv-1")
	first.IngestToken = "ingest-secret-1"
	_, _, rec, err := Write(path, first)
	if err != nil {
		t.Fatal(err)
	}
	again := first
	again.Prior, again.First = rec, false
	if _, _, _, err := Write(path, again); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path + ".cardo-flash.bak"); err == nil {
		t.Errorf("a backup was written from a file enrollment made:\n%s", b)
	}
}

func TestWriteBacksUpOnceAndWrites0600(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	original := []byte(`{"model": "claude-opus-5-5"}`)
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}

	_, _, rec, err := Write(path, target("https://s.example", "srv-1"))
	if err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(path + ".cardo-flash.bak")
	if err != nil {
		t.Fatalf("no backup: %v", err)
	}
	if string(backup) != string(original) {
		t.Errorf("backup = %q, want the original bytes", backup)
	}

	// A second write must keep the original backup: it is the file before the first enrollment.
	again := target("https://s.example", "srv-1")
	again.Prior, again.First = rec, false
	if _, _, _, err := Write(path, again); err != nil {
		t.Fatal(err)
	}
	if backup2 := mustRead(t, path+".cardo-flash.bak"); string(backup2) != string(original) {
		t.Errorf("backup after re-enroll = %q, want the original bytes", backup2)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("settings.json mode = %o, want 0600", perm)
	}
}

func TestWriteCreatesMissingSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "settings.json")
	if _, after, _, err := Write(path, target("https://s.example", "srv-1")); err != nil {
		t.Fatal(err)
	} else if !strings.Contains(string(after), "https://s.example") {
		t.Errorf("written settings = %q, want the server URL in it", after)
	}
	if _, err := os.Stat(path + ".cardo-flash.bak"); !os.IsNotExist(err) {
		t.Error("a backup appeared for a file that did not exist")
	}
}

func TestCheckWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"env": {"OTEL_EXPORTER_OTLP_ENDPOINT": "https://collector.example"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Check(path, target("https://s.example", "srv-1")); !errors.Is(err, enroll.ErrOtherTelemetry) {
		t.Errorf("Check = %v, want ErrOtherTelemetry", err)
	}
	if err := Check(filepath.Join(t.TempDir(), "missing.json"), target("https://s.example", "srv-1")); err != nil {
		t.Errorf("Check on a missing file = %v, want nil", err)
	}
	if _, err := os.Stat(path + ".cardo-flash.bak"); !os.IsNotExist(err) {
		t.Error("Check wrote a backup")
	}
}

// TestWriteKeepsALinkedSettingsFileALink: many people keep ~/.claude/settings.json in a dotfiles
// checkout and link to it. The write replaces the file the link points to, so the link survives
// and the checkout gets the change, and no temporary file is left beside it.
func TestWriteKeepsALinkedSettingsFileALink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "dotfiles", "settings.json")
	if err := os.MkdirAll(filepath.Dir(real), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte(`{"model": "opus"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "settings.json")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("cannot make a symlink here: %v", err)
	}
	if _, _, _, err := Write(link, target("https://s.example", "srv-1")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("settings.json is no longer a link (%v)", err)
	}
	b, err := os.ReadFile(real)
	if err != nil || !strings.Contains(string(b), `"model": "opus"`) || !strings.Contains(string(b), "OTEL_EXPORTER_OTLP_ENDPOINT") {
		t.Errorf("the linked file did not get the change: %s", b)
	}
	for _, d := range []string{dir, filepath.Dir(real)} {
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".tmp") {
				t.Errorf("temporary file left behind: %s", e.Name())
			}
		}
	}
}
