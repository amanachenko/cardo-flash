package claude

// --remove takes out exactly what enrollment put in: the server's own hooks and every env value
// it wrote, with the values it replaced put back. Anything the developer added or changed since
// stays, and a file nobody touched since comes back byte for byte.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/enroll"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func settingsPath(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func owners(server, id string) []enroll.Owner {
	return []enroll.Owner{{ServerURL: server, ServerID: id}}
}

func enrollInto(t *testing.T, path string, tg enroll.SettingsTarget) map[string]enroll.EnvChange {
	t.Helper()
	_, _, rec, err := Write(path, tg)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	return rec
}

func TestRemoveGivesBackTheExactFileWhenNothingChangedSince(t *testing.T) {
	path := settingsPath(t, developerSettings)
	before := sha256Hex([]byte(developerSettings))
	rec := enrollInto(t, path, target("https://cardo.example.com", "srv-1"))
	if sha256Hex(mustRead(t, path)) == before {
		t.Fatal("Write did not change the file")
	}

	exact, err := Remove(path, owners("https://cardo.example.com", "srv-1"), rec)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if !exact {
		t.Error("Remove reported not exact; nothing changed since enrollment")
	}
	if got := sha256Hex(mustRead(t, path)); got != before {
		t.Errorf("after remove:\n%s\nwant the original bytes", mustRead(t, path))
	}
	if _, err := os.Stat(path + ".cardo-flash.bak"); !os.IsNotExist(err) {
		t.Error("the backup survived an exact restore")
	}
}

func TestRemoveKeepsWhatTheDeveloperChangedSince(t *testing.T) {
	path := settingsPath(t, developerSettings)
	rec := enrollInto(t, path, target("https://cardo.example.com", "srv-1"))

	// After enrolling the developer adds a key, sets a value of their own on one of ours, and
	// adds a hook of their own.
	doc := decode(t, mustRead(t, path))
	doc["alwaysThinkingEnabled"] = true
	doc["env"].(map[string]any)["OTEL_RESOURCE_ATTRIBUTES"] = "team=mine"
	hooks := doc["hooks"].(map[string]any)
	hooks["PreCompact"] = []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "mine.sh"}}}}
	enc, _ := json.MarshalIndent(doc, "", "  ")
	if err := os.WriteFile(path, append(enc, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	exact, err := Remove(path, owners("https://cardo.example.com", "srv-1"), rec)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if exact {
		t.Error("reported exact although the developer changed the file since")
	}
	raw := string(mustRead(t, path))
	for _, kept := range []string{`"alwaysThinkingEnabled": true`, `"team=mine"`, "mine.sh", "their-hook.sh", "other-tool.example", "sid=srv-other", `"THEIR_FLAG": "keep-me"`} {
		if !strings.Contains(raw, kept) {
			t.Errorf("the developer's %s was lost:\n%s", kept, raw)
		}
	}
	for _, gone := range []string{"cardo.example.com", "OTEL_EXPORTER_OTLP_PROTOCOL", "CLAUDE_CODE_ENABLE_TELEMETRY"} {
		if strings.Contains(raw, gone) {
			t.Errorf("an entry of ours survived (%q):\n%s", gone, raw)
		}
	}
	// The content flag enroll set to 0 had been 1: it goes back to 1.
	if env := decode(t, []byte(raw))["env"].(map[string]any); env["OTEL_LOG_USER_PROMPTS"] != "1" {
		t.Errorf("OTEL_LOG_USER_PROMPTS = %v, want the developer's 1 back", env["OTEL_LOG_USER_PROMPTS"])
	}
	if _, err := os.Stat(path + ".cardo-flash.bak"); err != nil {
		t.Error("the backup was deleted although the file did not come back exactly")
	}
}

func TestRemovePutsBackTheTelemetryItReplaced(t *testing.T) {
	original := `{
  "env": {
    "OTEL_EXPORTER_OTLP_ENDPOINT": "https://collector.example",
    "OTEL_EXPORTER_OTLP_HEADERS": "x-api-key=theirs",
    "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT": "https://logs.example",
    "CLAUDE_CODE_ENABLE_TELEMETRY": "1"
  }
}
`
	path := settingsPath(t, original)
	tg := target("https://cardo.example.com", "srv-1")
	tg.IngestToken = "ingest-tok"
	tg.ReplaceOTel = true
	rec := enrollInto(t, path, tg)
	if strings.Contains(string(mustRead(t, path)), "collector.example") {
		t.Fatal("the other collector is still the endpoint after --replace-otel")
	}
	if _, err := Remove(path, owners("https://cardo.example.com", "srv-1"), rec); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	env := decode(t, mustRead(t, path))["env"].(map[string]any)
	for k, want := range map[string]string{
		"OTEL_EXPORTER_OTLP_ENDPOINT":      "https://collector.example",
		"OTEL_EXPORTER_OTLP_HEADERS":       "x-api-key=theirs",
		"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT": "https://logs.example",
		"CLAUDE_CODE_ENABLE_TELEMETRY":     "1",
	} {
		if env[k] != want {
			t.Errorf("%s = %v, want %s back", k, env[k], want)
		}
	}
	if len(env) != 4 {
		t.Errorf("env = %v, want only the four original keys", env)
	}
}

func TestRemoveStripsCreatedFile(t *testing.T) {
	path := settingsPath(t, "")
	rec := enrollInto(t, path, target("https://s1.example", "srv-1"))
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("settings.json missing after Write: %v", err)
	}
	if _, err := Remove(path, owners("https://s1.example", "srv-1"), rec); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("settings.json survived --remove; it did not exist before enrollment")
	}
}

// An enrollment made before the record existed wrote hooks without a server id and kept no
// record: remove still finds exactly its entries by the server's address and values.
func TestRemoveUndoesAnOlderEnrollment(t *testing.T) {
	legacy := `{
  "model": "opus",
  "env": {
    "THEIRS": "1",
    "OTEL_EXPORTER_OTLP_ENDPOINT": "https://cardo.example.com",
    "OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer tok",
    "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
    "OTEL_LOG_USER_PROMPTS": "0"
  },
  "hooks": {
    "Stop": [
      {"hooks": [{"type": "http", "url": "https://cardo.example.com/v1/hooks?k=tok", "timeout": 1}]},
      {"hooks": [{"type": "http", "url": "https://other-tool.example/v1/hooks", "timeout": 1}]}
    ]
  }
}
`
	path := settingsPath(t, legacy)
	if _, err := Remove(path, owners("https://cardo.example.com", "srv-1"), nil); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	raw := string(mustRead(t, path))
	for _, gone := range []string{"cardo.example.com", "Bearer tok", "OTEL_EXPORTER_OTLP_PROTOCOL", "OTEL_LOG_USER_PROMPTS"} {
		if strings.Contains(raw, gone) {
			t.Errorf("%q survived:\n%s", gone, raw)
		}
	}
	for _, kept := range []string{`"model": "opus"`, `"THEIRS": "1"`, "other-tool.example"} {
		if !strings.Contains(raw, kept) {
			t.Errorf("%s was lost:\n%s", kept, raw)
		}
	}
}

func TestRemoveIsANoOpOnAnUntouchedFile(t *testing.T) {
	path := settingsPath(t, developerSettings)
	before := sha256Hex([]byte(developerSettings))
	exact, err := Remove(path, owners("https://cardo.example.com", "srv-1"), map[string]enroll.EnvChange{})
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if exact {
		t.Error("reported exact without changing anything")
	}
	if got := sha256Hex(mustRead(t, path)); got != before {
		t.Errorf("Remove rewrote a file that had nothing of ours (sha256 %s != %s)", got, before)
	}
}

func TestRemoveOnNothingIsFine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent.json")
	if _, err := Remove(path, owners("https://s.example", "srv-1"), nil); err != nil {
		t.Fatalf("Remove on a missing file: %v", err)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return raw
}

// After a --switch whose binding could not be written, Restore brings back the old server's
// entries, which the merge had dropped; Remove alone could only take the new ones out.
func TestRestorePutsTheOldEnrollmentBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"model": "opus"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, rec, err := Write(path, target("https://a.example", "srv-a"))
	if err != nil {
		t.Fatal(err)
	}
	onA, _ := os.ReadFile(path)

	switchTo := target("https://b.example", "srv-b")
	switchTo.First = false
	switchTo.Owners = append(switchTo.Owners, enroll.Owner{ServerURL: "https://a.example", ServerID: "srv-a"})
	switchTo.Prior = rec
	before, after, _, err := Write(path, switchTo)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(after), "a.example") {
		t.Fatalf("the switch kept the old server's entries:\n%s", after)
	}

	restored, err := Restore(path, before, after)
	if err != nil || !restored {
		t.Fatalf("Restore = %v, %v, want true", restored, err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(onA) {
		t.Errorf("after Restore:\n%s\nwant the file as it was on server A:\n%s", got, onA)
	}
}

// A file the developer changed after enroll wrote it is theirs: Restore leaves it alone.
func TestRestoreLeavesAChangedFileAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"model": "opus"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, after, _, err := Write(path, target("https://a.example", "srv-a"))
	if err != nil {
		t.Fatal(err)
	}
	changed := append(append([]byte{}, after...), ' ')
	if err := os.WriteFile(path, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	restored, err := Restore(path, before, after)
	if err != nil || restored {
		t.Fatalf("Restore = %v, %v, want false and no error", restored, err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(changed) {
		t.Errorf("Restore wrote over a changed file:\n%s", got)
	}
}

// A settings file enroll created is deleted again.
func TestRestoreDeletesAFileEnrollCreated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	before, after, _, err := Write(path, target("https://a.example", "srv-a"))
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 0 {
		t.Fatalf("before = %q, want empty for a file that did not exist", before)
	}
	if restored, err := Restore(path, before, after); err != nil || !restored {
		t.Fatalf("Restore = %v, %v, want true", restored, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("settings.json still exists after Restore (%v)", err)
	}
}
