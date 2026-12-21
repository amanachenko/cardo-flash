package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitCreatesSecretsOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data dir with spaces")
	res, err := Init(InitOptions{DataDir: dir})
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	if !res.Created {
		t.Fatal("first init must report Created")
	}
	if res.Config.ServerID == "" || res.Config.AdminToken == "" || res.Config.IngestToken == "" {
		t.Fatal("server_id, admin_token and ingest_token must be generated")
	}
	if res.Config.AdminToken == res.Config.IngestToken {
		t.Fatal("admin_token and ingest_token must be independent")
	}
	if res.Config.EnrollToken != "" {
		t.Fatal("a fresh config has a shared enrollment token; only one-time invites may enroll")
	}

	st, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat data dir: %v", err)
	}
	if perm := st.Mode().Perm(); perm != 0o700 {
		t.Errorf("data dir mode = %o, want 700", perm)
	}

	salt := readSecret(t, SaltPath(dir))
	if len(salt) != 64 {
		t.Errorf("salt length = %d, want 64 hex chars", len(salt))
	}
	if strings.Trim(salt, "0123456789abcdef") != "" {
		t.Errorf("salt is not lowercase hex: %q", salt)
	}
	readSecret(t, ConfigPath(dir)) // exists and is 0600

	// Idempotent rerun: identifiers survive, defaults do not overwrite config.
	res2, err := Init(InitOptions{DataDir: dir, Bind: "0.0.0.0", Port: 9999})
	if err != nil {
		t.Fatalf("second init: %v", err)
	}
	if res2.Created {
		t.Fatal("second init must not report Created")
	}
	if res2.Config.ServerID != res.Config.ServerID ||
		res2.Config.IngestToken != res.Config.IngestToken ||
		res2.Config.AdminToken != res.Config.AdminToken {
		t.Fatal("second init regenerated identifiers")
	}
	if res2.Config.Bind != DefaultBind || res2.Config.Port != DefaultPort {
		t.Errorf("defaults overwrote config: bind=%s port=%d", res2.Config.Bind, res2.Config.Port)
	}

	// An explicit bind or port is the caller's choice and updates the config.
	res3, err := Init(InitOptions{DataDir: dir, Bind: "0.0.0.0", Port: 9999, UpdateBindPort: true})
	if err != nil {
		t.Fatalf("third init: %v", err)
	}
	if res3.Config.Bind != "0.0.0.0" || res3.Config.Port != 9999 {
		t.Errorf("explicit bind/port not applied: %s:%d", res3.Config.Bind, res3.Config.Port)
	}
	if saltAgain := readSecret(t, SaltPath(dir)); saltAgain != salt {
		t.Fatal("salt changed across inits")
	}
}

func TestInitRefusesSaltWithoutConfig(t *testing.T) {
	dir := t.TempDir()
	original := strings.Repeat("ab", 32)
	if err := os.WriteFile(SaltPath(dir), []byte(original+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Init(InitOptions{DataDir: dir})
	if err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("err = %v, want a refusal", err)
	}
	if got := readSecret(t, SaltPath(dir)); got != original {
		t.Fatalf("salt was touched: %q", got)
	}
}

func TestInitRefusesMissingSalt(t *testing.T) {
	dir := t.TempDir()
	res, err := Init(InitOptions{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(SaltPath(dir)); err != nil {
		t.Fatal(err)
	}
	if _, err := Init(InitOptions{DataDir: res.Config.DataDir}); err == nil || !strings.Contains(err.Error(), "salt") {
		t.Fatalf("err = %v, want a salt complaint", err)
	}
}

func TestLoadMissingConfig(t *testing.T) {
	_, err := Load(t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "init") {
		t.Fatalf("err = %v, want 'run init first'", err)
	}
}

func readSecret(t *testing.T, path string) string {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Errorf("%s mode = %o, want 600", path, perm)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return strings.TrimSpace(string(raw))
}
