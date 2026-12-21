package enroll

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The developer-side flow: the one-server binding, the health gate, --switch and --remove. The
// settings adapter and the HTTP client are fakes here; the real pair is exercised end to end in
// internal/adapter/http (enroll_e2e_test.go).

type fakeAPI struct {
	health     Health
	healthErr  error
	result     Result
	enrollErr  error
	gotEmails  []string
	gotTokens  []string
	enrollCall int
	gotKeys    []string
	meURL      string
	meErr      error
}

func (f *fakeAPI) RenewMe(_ context.Context, key string) (string, error) {
	f.gotKeys = append(f.gotKeys, key)
	return f.meURL, f.meErr
}

func (f *fakeAPI) Health(context.Context) (Health, error) { return f.health, f.healthErr }

func (f *fakeAPI) Enroll(_ context.Context, email, token, appVersion string) (Result, error) {
	f.enrollCall++
	f.gotEmails = append(f.gotEmails, email)
	f.gotTokens = append(f.gotTokens, token)
	return f.result, f.enrollErr
}

type fakeSettings struct {
	before, after []byte
	checkErr      error
	writeErr      error
	wrote         []string
	ingest        []string
	targets       []SettingsTarget
	record        map[string]EnvChange
	removeCalls   int
	removeOwners  []Owner
	removeRecord  map[string]EnvChange
	removeResult  bool
	removeErr     error
	restoreCalls  int
	restoreArgs   [2][]byte
	restored      bool
	restoreErr    error
}

func (f *fakeSettings) Check(t SettingsTarget) error { return f.checkErr }

func (f *fakeSettings) Write(t SettingsTarget) ([]byte, []byte, map[string]EnvChange, error) {
	f.wrote = append(f.wrote, t.ServerURL)
	f.ingest = append(f.ingest, t.IngestToken)
	f.targets = append(f.targets, t)
	return f.before, f.after, f.record, f.writeErr
}

func (f *fakeSettings) Restore(before, after []byte) (bool, error) {
	f.restoreCalls++
	f.restoreArgs = [2][]byte{before, after}
	return f.restored, f.restoreErr
}

func (f *fakeSettings) Remove(owners []Owner, record map[string]EnvChange) (bool, error) {
	f.removeCalls++
	f.removeOwners, f.removeRecord = owners, record
	return f.removeResult, f.removeErr
}

type stubClock struct{ at time.Time }

func (c stubClock) Now() time.Time { return c.at }

func healthy(id string) Health {
	return Health{OK: true, DB: "rw", ServerID: id, SaltVersion: "v1", Version: "0.2.0"}
}

// mergedBytes is a settings document that differs only in env and hooks - the shape a real
// merge produces.
const mergedBefore = `{"model": "opus", "env": {"THEIR_OWN": "1"}, "hooks": {}}` + "\n"

const mergedAfter = `{"model": "opus", "env": {"THEIR_OWN": "1", "OTEL_EXPORTER_OTLP_ENDPOINT": "https://s1.example"}, "hooks": {"SessionStart": [{"hooks": [{"type": "http", "url": "https://s1.example/v1/hooks", "timeout": 1}]}]}}` + "\n"

func newClient(t *testing.T, api *fakeAPI, settings *fakeSettings) *Client {
	t.Helper()
	dir := t.TempDir()
	return &Client{
		API:          api,
		Settings:     settings,
		Clock:        stubClock{at: time.Unix(1700000000, 0)},
		StatePath:    filepath.Join(dir, ".cardo-flash", "client.json"),
		SettingsPath: filepath.Join(dir, ".claude", "settings.json"),
	}
}

func TestEnrollBindsOneServerAndKeepsNoSecrets(t *testing.T) {
	api := &fakeAPI{health: healthy("srv-1"), result: Result{ServerID: "srv-1", Name: "box"}}
	settings := &fakeSettings{before: []byte(mergedBefore), after: []byte(mergedAfter)}
	c := newClient(t, api, settings)

	rep, err := c.Enroll(context.Background(), Options{
		ServerURL: "https://s1.example/", ServerID: "srv-1", Token: "tok-secret",
		Email: "dev@example.org", AppVersion: "0.2.0",
	})
	if err != nil {
		t.Fatalf("Enroll: %v", err)
	}
	if rep.ServerURL != "https://s1.example" {
		t.Errorf("ServerURL = %q, want the trailing slash trimmed", rep.ServerURL)
	}
	if rep.ServerName != "box" || rep.ServerID != "srv-1" {
		t.Errorf("report server = %q/%q, want the name the server answered with", rep.ServerName, rep.ServerID)
	}
	if strings.Join(rep.ChangedKeys, ",") != "env,hooks" {
		t.Errorf("ChangedKeys = %v, want exactly [env hooks]", rep.ChangedKeys)
	}
	if rep.HooksEvents != 1 || rep.HooksURL != "https://s1.example/v1/hooks" {
		t.Errorf("hooks = %d -> %q", rep.HooksEvents, rep.HooksURL)
	}

	raw, err := os.ReadFile(c.StatePath)
	if err != nil {
		t.Fatalf("read binding: %v", err)
	}
	for _, secret := range []string{"tok-secret", "dev@example.org", "email", "token"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("client.json contains %q; the binding keeps no token and no email", secret)
		}
	}
	if !strings.Contains(string(raw), `"server_url": "https://s1.example"`) || !strings.Contains(string(raw), `"server_id": "srv-1"`) {
		t.Errorf("client.json = %s, want server_url and server_id", raw)
	}
	if !strings.Contains(string(raw), `"enrolled_at": 1700000000`) {
		t.Errorf("client.json = %s, want the clock's enrolled_at", raw)
	}
	info, err := os.Stat(c.StatePath)
	if err != nil {
		t.Fatalf("stat binding: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("client.json mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestSecondServerIsRefusedWithoutSwitch(t *testing.T) {
	api := &fakeAPI{health: healthy("srv-1"), result: Result{ServerID: "srv-1"}}
	settings := &fakeSettings{before: []byte(mergedBefore), after: []byte(mergedAfter)}
	c := newClient(t, api, settings)

	if _, err := c.Enroll(context.Background(), Options{ServerURL: "https://s1.example", ServerID: "srv-1", Email: "dev@example.org"}); err != nil {
		t.Fatalf("first Enroll: %v", err)
	}
	api.health = healthy("srv-2")
	_, err := c.Enroll(context.Background(), Options{ServerURL: "https://s2.example", ServerID: "srv-2", Email: "dev@example.org"})
	if err == nil || !strings.Contains(err.Error(), "--switch") {
		t.Fatalf("second Enroll error = %v, want a refusal naming --switch", err)
	}
	if !strings.Contains(err.Error(), "https://s1.example") {
		t.Errorf("refusal does not name the current server: %v", err)
	}
	if api.enrollCall != 1 {
		t.Errorf("POST /v1/enroll was called %d times, want 1 (the refusal happens before the POST)", api.enrollCall)
	}
	if len(settings.wrote) != 1 {
		t.Errorf("settings writes = %v, want exactly the first enrollment's", settings.wrote)
	}
	raw, _ := os.ReadFile(c.StatePath)
	if !strings.Contains(string(raw), "https://s1.example") {
		t.Errorf("binding changed on a refused second server: %s", raw)
	}
}

func TestSwitchBacksUpOldBindingAndMoves(t *testing.T) {
	api := &fakeAPI{health: healthy("srv-1"), result: Result{ServerID: "srv-1"}}
	settings := &fakeSettings{before: []byte(mergedBefore), after: []byte(mergedAfter)}
	c := newClient(t, api, settings)

	if _, err := c.Enroll(context.Background(), Options{ServerURL: "https://s1.example", ServerID: "srv-1", Email: "dev@example.org"}); err != nil {
		t.Fatalf("first Enroll: %v", err)
	}
	api.health = healthy("srv-2")
	api.result = Result{ServerID: "srv-2", Name: "other"}
	rep, err := c.Enroll(context.Background(), Options{ServerURL: "https://s2.example", ServerID: "srv-2", Email: "dev@example.org", Switch: true})
	if err != nil {
		t.Fatalf("switch Enroll: %v", err)
	}
	if rep.SwitchedFrom != "https://s1.example" {
		t.Errorf("SwitchedFrom = %q, want the old server", rep.SwitchedFrom)
	}
	raw, _ := os.ReadFile(c.StatePath)
	if !strings.Contains(string(raw), "https://s2.example") || strings.Contains(string(raw), "https://s1.example") {
		t.Errorf("binding after switch = %s, want only the new server", raw)
	}
	old, err := os.ReadFile(c.StatePath + ".cardo-flash.bak")
	if err != nil {
		t.Fatalf("read old binding backup: %v", err)
	}
	if !strings.Contains(string(old), "https://s1.example") {
		t.Errorf("old binding backup = %s, want the previous binding", old)
	}
}

func TestServerDownWritesNothing(t *testing.T) {
	for name, api := range map[string]*fakeAPI{
		"unreachable":    {healthErr: errors.New("connection refused")},
		"probe failed":   {health: Health{OK: false}},
		"wrong server":   {health: healthy("other-id")},
		"no salt":        {health: Health{OK: true, DB: "rw", ServerID: "srv-1"}},
		"POST refused":   {health: healthy("srv-1"), enrollErr: errors.New("401 invalid or used invite")},
		"settings error": {health: healthy("srv-1"), result: Result{ServerID: "srv-1"}},
	} {
		settings := &fakeSettings{before: []byte(mergedBefore), after: []byte(mergedAfter)}
		if name == "settings error" {
			settings.writeErr = errors.New("disk full")
		}
		c := newClient(t, api, settings)
		_, err := c.Enroll(context.Background(), Options{ServerURL: "https://s1.example", ServerID: "srv-1", Token: "t", Email: "dev@example.org"})
		if err == nil {
			t.Errorf("%s: Enroll succeeded", name)
			continue
		}
		if name == "settings error" {
			// The POST already spent the invite: the error must say a new one is needed, and
			// no binding may claim an enrollment the settings do not hold.
			if !strings.Contains(err.Error(), "new invite") {
				t.Errorf("settings error: %v, want it to say a new invite is needed", err)
			}
			if _, statErr := os.Stat(c.StatePath); !os.IsNotExist(statErr) {
				t.Errorf("settings error: client.json exists after the settings write failed")
			}
			continue
		}
		if _, statErr := os.Stat(c.StatePath); !os.IsNotExist(statErr) {
			t.Errorf("%s: client.json exists after the refusal", name)
		}
		if len(settings.wrote) != 0 {
			t.Errorf("%s: settings were written (%v)", name, settings.wrote)
		}
		if api.enrollCall != 0 && name != "POST refused" && name != "settings error" {
			t.Errorf("%s: the POST ran before the gate passed", name)
		}
	}
}

// A binding that cannot be written after the settings were: the settings entries this run wrote
// are taken back out, so the machine is not left sending telemetry with no client.json that
// --remove could go by.
func TestBindingFailureTakesTheSettingsBackOut(t *testing.T) {
	api := &fakeAPI{health: healthy("srv-1"), result: Result{ServerID: "srv-1"}}
	record := map[string]EnvChange{"OTEL_EXPORTER_OTLP_ENDPOINT": {Wrote: "h"}}
	settings := &fakeSettings{before: []byte(mergedBefore), after: []byte(mergedAfter), record: record}
	c := newClient(t, api, settings)
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop this user's writes here")
	}
	dir := filepath.Join(t.TempDir(), "read-only")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	c.StatePath = filepath.Join(dir, "client.json") // there is none to read, and it cannot be written

	_, err := c.Enroll(context.Background(), Options{ServerURL: "https://s1.example", ServerID: "srv-1", Token: "t", Email: "dev@example.org"})
	if err == nil {
		t.Fatal("Enroll succeeded with an unwritable client.json")
	}
	if !strings.Contains(err.Error(), "new invite") || !strings.Contains(err.Error(), "taken back out") {
		t.Errorf("error = %v, want it to say the entries were taken out and a new invite is needed", err)
	}
	if settings.removeCalls != 1 {
		t.Fatalf("Remove called %d times, want 1", settings.removeCalls)
	}
	if len(settings.removeOwners) != 1 || settings.removeOwners[0] != (Owner{ServerURL: "https://s1.example", ServerID: "srv-1"}) {
		t.Errorf("Remove owners = %v, want only this server", settings.removeOwners)
	}
	if _, ok := settings.removeRecord["OTEL_EXPORTER_OTLP_ENDPOINT"]; !ok {
		t.Errorf("Remove record = %v, want the record this run's Write returned", settings.removeRecord)
	}
}

// A --switch whose old binding cannot be backed up puts the settings file back to the bytes this
// run replaced. The merge had already dropped the old server's entries, so taking out only the new
// ones would leave the machine sending nowhere while client.json still names the old server.
func TestFailedSwitchPutsTheSettingsBack(t *testing.T) {
	api := &fakeAPI{health: healthy("srv-2"), result: Result{ServerID: "srv-2"}}
	settings := &fakeSettings{before: []byte(mergedBefore), after: []byte(mergedAfter), restored: true}
	c := newClient(t, api, settings)
	old := []byte(`{"server_url": "https://s1.example", "server_id": "srv-1"}` + "\n")
	if err := writeFile0600(c.StatePath, old); err != nil {
		t.Fatal(err)
	}
	// A folder where the backup of the old binding goes: writing the backup fails on every system.
	if err := os.Mkdir(c.StatePath+".cardo-flash.bak", 0o700); err != nil {
		t.Fatal(err)
	}

	_, err := c.Enroll(context.Background(), Options{ServerURL: "https://s2.example", ServerID: "srv-2", Token: "t", Email: "dev@example.org", Switch: true})
	if err == nil {
		t.Fatal("Enroll succeeded with a backup it could not write")
	}
	if !strings.Contains(err.Error(), "back as it was") || !strings.Contains(err.Error(), "new invite") {
		t.Errorf("error = %v, want it to say the settings are back as they were and a new invite is needed", err)
	}
	if settings.restoreCalls != 1 || string(settings.restoreArgs[0]) != mergedBefore || string(settings.restoreArgs[1]) != mergedAfter {
		t.Errorf("Restore called %d times with %q, want once with the bytes Write returned", settings.restoreCalls, settings.restoreArgs)
	}
	if settings.removeCalls != 0 {
		t.Errorf("Remove called %d times: the old bytes already hold the old enrollment", settings.removeCalls)
	}
	got, ok, err := ReadBinding(c.StatePath)
	if err != nil || !ok || got.ServerID != "srv-1" {
		t.Errorf("client.json = %+v (found %v, %v), want the old server's binding untouched", got, ok, err)
	}
}

func TestHealthGateAcceptsOnlyTheGivenServer(t *testing.T) {
	api := &fakeAPI{health: healthy("srv-1"), result: Result{ServerID: "srv-1"}}
	c := newClient(t, api, &fakeSettings{before: []byte(mergedBefore), after: []byte(mergedAfter)})
	_, err := c.Enroll(context.Background(), Options{ServerURL: "https://s1.example", ServerID: "srv-9", Email: "dev@example.org"})
	if !errors.Is(err, ErrNotThisServer) {
		t.Fatalf("error = %v, want ErrNotThisServer", err)
	}
	if strings.Contains(err.Error(), "tok") {
		t.Errorf("refusal leaks the token: %v", err)
	}
}

func TestRemoveRestoresStateAndCallsSettingsRemove(t *testing.T) {
	api := &fakeAPI{health: healthy("srv-1"), result: Result{ServerID: "srv-1"}}
	settings := &fakeSettings{before: []byte(mergedBefore), after: []byte(mergedAfter), removeResult: true}
	c := newClient(t, api, settings)
	if _, err := c.Enroll(context.Background(), Options{ServerURL: "https://s1.example", ServerID: "srv-1", Email: "dev@example.org"}); err != nil {
		t.Fatalf("Enroll: %v", err)
	}
	// A switch first, so both binding files exist at remove time.
	api.health = healthy("srv-2")
	api.result = Result{ServerID: "srv-2"}
	if _, err := c.Enroll(context.Background(), Options{ServerURL: "https://s2.example", ServerID: "srv-2", Email: "dev@example.org", Switch: true}); err != nil {
		t.Fatalf("switch: %v", err)
	}

	rep, err := c.Remove(context.Background())
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if !rep.Exact || !rep.StateRemoved {
		t.Errorf("RemoveReport = %+v, want exact and state removed", rep)
	}
	if settings.removeCalls != 1 {
		t.Errorf("settings.Remove calls = %d, want 1", settings.removeCalls)
	}
	// Remove names the bound server, so only its entries come out.
	if len(settings.removeOwners) != 1 || settings.removeOwners[0].ServerID != "srv-2" || settings.removeOwners[0].ServerURL != "https://s2.example" {
		t.Errorf("Remove owners = %+v, want the bound server only", settings.removeOwners)
	}
	for _, p := range []string{c.StatePath, c.StatePath + ".cardo-flash.bak"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s survived --remove", p)
		}
	}
}

func TestDiffKeysPinEnvAndHooksOnly(t *testing.T) {
	changed, env, err := DiffKeys([]byte(mergedBefore), []byte(mergedAfter))
	if err != nil {
		t.Fatalf("DiffKeys: %v", err)
	}
	if strings.Join(changed, ",") != "env,hooks" {
		t.Errorf("changed = %v, want [env hooks] and nothing else", changed)
	}
	if strings.Join(env, ",") != "OTEL_EXPORTER_OTLP_ENDPOINT" {
		t.Errorf("env changes = %v, want the endpoint key only", env)
	}
}

func TestResolveEmail(t *testing.T) {
	in := func(s string) *strings.Reader { return strings.NewReader(s) }

	if got, err := ResolveEmail("Dev@Example.ORG", "git@example.org", nil, nil); err != nil || got != "dev@example.org" {
		t.Errorf("explicit = %q, %v; want the normalized flag value", got, err)
	}
	if _, err := ResolveEmail("not-an-email", "", nil, nil); !errors.Is(err, ErrBadEmail) {
		t.Errorf("bad explicit error = %v, want ErrBadEmail", err)
	}
	// No terminal: git is the fallback.
	if got, err := ResolveEmail("", "Git@Example.ORG", nil, nil); err != nil || got != "git@example.org" {
		t.Errorf("git fallback = %q, %v", got, err)
	}
	if _, err := ResolveEmail("", "", nil, nil); err == nil {
		t.Error("no sources succeeded; want an error naming --email")
	}
	// With a terminal: the prompt wins over git, and an empty line takes the git default.
	if got, err := ResolveEmail("", "git@example.org", in("Typed@Example.ORG\n"), nil); err != nil || got != "typed@example.org" {
		t.Errorf("prompt = %q, %v", got, err)
	}
	if got, err := ResolveEmail("", "git@example.org", in("\n"), nil); err != nil || got != "git@example.org" {
		t.Errorf("prompt default = %q, %v", got, err)
	}
	if _, err := ResolveEmail("", "", in("\n"), nil); !errors.Is(err, ErrBadEmail) {
		t.Errorf("empty prompt with no default = %v, want ErrBadEmail", err)
	}
}

// A plain-http server on another machine is refused before anything is sent or written: the
// enrollment carries the email, and the hooks carry the ingest token.
func TestPlainHTTPToAnotherMachineIsRefused(t *testing.T) {
	for _, server := range []string{"http://10.0.0.5:8080", "http://cardo.example.com", "ftp://cardo.example.com", "cardo.example.com",
		// loopback, but not as the scripts name it: enroll.sh would refuse them, so enroll does too
		"http://127.0.0.2:8080", "http://LOCALHOST:8080", "http://[0:0:0:0:0:0:0:1]:8080"} {
		api := &fakeAPI{health: healthy("srv-1"), result: Result{ServerID: "srv-1"}}
		settings := &fakeSettings{before: []byte(mergedBefore), after: []byte(mergedAfter)}
		c := newClient(t, api, settings)
		if _, err := c.Enroll(context.Background(), Options{ServerURL: server, ServerID: "srv-1", Email: "dev@example.org"}); err == nil {
			t.Errorf("%s: enrolled, want a refusal", server)
		}
		if api.enrollCall != 0 || len(settings.wrote) != 0 {
			t.Errorf("%s: %d enroll calls, %d writes; want none", server, api.enrollCall, len(settings.wrote))
		}
	}
	for _, server := range []string{"https://cardo.example.com", "http://127.0.0.1:8080", "http://localhost:8080", "http://[::1]:8080"} {
		if err := CheckServerURL(server); err != nil {
			t.Errorf("%s: refused (%v), want accepted", server, err)
		}
	}
}

// Another tool's telemetry endpoint stops enrollment before the invite is spent.
func TestSettingsConflictStopsBeforeTheInviteIsSpent(t *testing.T) {
	api := &fakeAPI{health: healthy("srv-1"), result: Result{ServerID: "srv-1"}}
	settings := &fakeSettings{before: []byte(mergedBefore), after: []byte(mergedAfter), checkErr: &OtherTelemetryError{Key: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: "https://collector.example"}}
	c := newClient(t, api, settings)
	_, err := c.Enroll(context.Background(), Options{ServerURL: "https://s1.example", ServerID: "srv-1", Token: "invite", Email: "dev@example.org"})
	if !errors.Is(err, ErrOtherTelemetry) {
		t.Fatalf("err = %v, want ErrOtherTelemetry", err)
	}
	if api.enrollCall != 0 || len(settings.wrote) != 0 {
		t.Errorf("%d enroll calls, %d writes; the invite must not be spent", api.enrollCall, len(settings.wrote))
	}
	if !strings.Contains(err.Error(), "--replace-otel") {
		t.Errorf("refusal does not say how to replace on purpose: %v", err)
	}
}

// The record of what enrollment changed is kept in client.json and handed back to the next
// enrollment (which may replace only those values) and to --remove.
func TestTheRecordTravelsFromEnrollToRemove(t *testing.T) {
	rec := map[string]EnvChange{"OTEL_EXPORTER_OTLP_ENDPOINT": {Wrote: "abc", Before: []byte(`"https://collector.example"`)}}
	api := &fakeAPI{health: healthy("srv-1"), result: Result{ServerID: "srv-1"}}
	settings := &fakeSettings{before: []byte(mergedBefore), after: []byte(mergedAfter), record: rec}
	c := newClient(t, api, settings)
	rep, err := c.Enroll(context.Background(), Options{ServerURL: "https://s1.example", ServerID: "srv-1", Email: "dev@example.org", ReplaceOTel: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.OTelReplaced != "https://collector.example" {
		t.Errorf("OTelReplaced = %q, want the endpoint that was replaced", rep.OTelReplaced)
	}
	if !settings.targets[0].ReplaceOTel || settings.targets[0].Legacy {
		t.Errorf("first target = %+v, want ReplaceOTel and not legacy", settings.targets[0])
	}
	if _, err := c.Enroll(context.Background(), Options{ServerURL: "https://s1.example", ServerID: "srv-1", Email: "dev@example.org"}); err != nil {
		t.Fatal(err)
	}
	if got := settings.targets[1].Prior["OTEL_EXPORTER_OTLP_ENDPOINT"]; got.Wrote != "abc" {
		t.Errorf("second enrollment's prior = %+v, want the first one's record", settings.targets[1].Prior)
	}
	if _, err := c.Remove(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := settings.removeRecord["OTEL_EXPORTER_OTLP_ENDPOINT"]; string(got.Before) != `"https://collector.example"` {
		t.Errorf("remove record = %+v, want the value to put back", settings.removeRecord)
	}
}

// Without a binding nothing says which settings are cardo-flash's, so --remove changes nothing.
func TestRemoveWithoutABindingChangesNothing(t *testing.T) {
	settings := &fakeSettings{}
	c := newClient(t, &fakeAPI{}, settings)
	if _, err := c.Remove(context.Background()); !errors.Is(err, ErrNotEnrolled) {
		t.Fatalf("err = %v, want ErrNotEnrolled", err)
	}
	if settings.removeCalls != 0 {
		t.Error("settings were touched without a binding")
	}
}
