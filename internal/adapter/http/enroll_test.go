package httpd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/adapter/sqlite"
	"github.com/amanachenko/cardo-flash/internal/app/enroll"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/platform"
	"github.com/amanachenko/cardo-flash/internal/platform/pseudonym"
)

// recordingEnroller is the use-case fake: it proves the invite gate runs before anything else can
// happen (a refused request must not reach the use case at all).
type recordingEnroller struct {
	calls []domain.Enrollment
	err   error
}

func (r *recordingEnroller) Enroll(_ context.Context, _, _ string) (domain.Enrollment, error) {
	if r.err != nil {
		return domain.Enrollment{}, r.err
	}
	r.calls = append(r.calls, domain.Enrollment{Pseudonym: "p", ServerID: "test-server-id"})
	return r.calls[0], nil
}

func (r *recordingEnroller) Prepare(_ string) (string, error) {
	if r.err != nil {
		return "", r.err
	}
	return "p", nil
}

func (r *recordingEnroller) Record(_ context.Context, pseudonym, _ string) (domain.Enrollment, error) {
	if r.err != nil {
		return domain.Enrollment{}, r.err
	}
	e := domain.Enrollment{Pseudonym: pseudonym, ServerID: "test-server-id"}
	r.calls = append(r.calls, e)
	return e, nil
}

// fakeSettingsStore serves settings rows: the owner's public address, or an old enroll_open row
// that must change nothing.
type fakeSettingsStore map[string]string

func (f fakeSettingsStore) Get(_ context.Context, key string) (string, error) { return f[key], nil }

const testEmail = "dev.person@example.org"

func enrollConfig() platform.Config {
	cfg := testConfig()
	cfg.SaltVersion = "v1"
	cfg.IngestToken = "ingest-secret-1"
	cfg.ReleaseURL = "https://example.invalid/releases"
	return cfg
}

func enrollMux(svc Enroller, cfg platform.Config, settings enrollSettings) *http.ServeMux {
	mux := http.NewServeMux()
	RegisterEnroll(mux, svc, cfg, "0.2.0", settings, newFakeInvites("test-token"), nil)
	return mux
}

// fakeInvites holds one-time invites by their raw value. A spent one no longer resolves, as in
// the store.
type fakeInvites map[string]*domain.EnrollInvite

func newFakeInvites(raw ...string) fakeInvites {
	f := fakeInvites{}
	for _, r := range raw {
		f[r] = &domain.EnrollInvite{ID: "inv-" + r}
	}
	return f
}

var errNoInvite = errors.New("no such invite")

func (f fakeInvites) ResolveEnrollInvite(_ context.Context, raw string) (domain.EnrollInvite, error) {
	if inv, ok := f[raw]; ok && inv.UsedAt == 0 {
		return *inv, nil
	}
	return domain.EnrollInvite{}, errNoInvite
}

func (f fakeInvites) FindEnrollInvite(_ context.Context, raw string) (domain.EnrollInvite, error) {
	if inv, ok := f[raw]; ok {
		return *inv, nil
	}
	return domain.EnrollInvite{}, errNoInvite
}

func (f fakeInvites) ConsumeEnrollInvite(_ context.Context, id, reservation string) error {
	for _, inv := range f {
		if inv.ID == id && inv.UsedAt == 0 {
			inv.UsedAt = 1
			return nil
		}
	}
	return errNoInvite
}

func (f fakeInvites) ReleaseEnrollInvite(_ context.Context, id, reservation string) error {
	for _, inv := range f {
		if inv.ID == id {
			inv.UsedAt = 0
		}
	}
	return nil
}

func (f fakeInvites) SettleEnrollInvite(_ context.Context, id, reservation string) error {
	for _, inv := range f {
		if inv.ID == id {
			inv.Label = ""
		}
	}
	return nil
}

func do(mux *http.ServeMux, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// Without an invite the route serves the script an enrolled machine needs, --me and --remove,
// with no token in it; an unknown invite is 404; only a valid one gets the enrollment script.
func TestEnrollShEnrollsOnlyWithAnInvite(t *testing.T) {
	mux := enrollMux(&recordingEnroller{}, enrollConfig(), nil)
	for name, url := range map[string]string{
		"no invite":    "/enroll.sh",
		"empty invite": "/enroll.sh?i=",
		"old ?t= link": "/enroll.sh?t=test-token",
	} {
		rec := do(mux, httptest.NewRequest(http.MethodGet, url, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200 (the --me and --remove script)", name, rec.Code)
		}
		body := rec.Body.String()
		for _, secret := range []string{"INVITE=", "ingest-secret-1", "test-token"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s: the script without a token carries %q", name, secret)
			}
		}
		if !strings.Contains(body, "--me | --remove) ;;") {
			t.Errorf("%s: the script without a token does not stop at anything but --me and --remove", name)
		}
	}
	rec := do(mux, httptest.NewRequest(http.MethodGet, "/enroll.sh?i=not-an-invite", nil))
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "SERVER_URL") {
		t.Errorf("unknown invite: status = %d, want 404 and no script", rec.Code)
	}
	rec = do(mux, httptest.NewRequest(http.MethodGet, "/enroll.sh?i=test-token", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "INVITE='test-token'") {
		t.Fatalf("valid invite: status = %d, want 200 and the enrollment script", rec.Code)
	}
	// Anyone who fetches the link gets the script, a link preview included, so the ingest token
	// is never in it: it comes only in the answer to the POST that spends the invite.
	if strings.Contains(rec.Body.String(), "ingest-secret-1") {
		t.Error("the enrollment script carries the ingest token")
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/x-shellscript") {
		t.Errorf("Content-Type = %q, want text/x-shellscript", ct)
	}
}

// TestEnrollShUsesThePublicURL: behind a second proxy the request can arrive as plain http on an
// inner host name. The script must still send the machine to the owner's public address, with
// Settings winning over the config, and fall back to the request only when neither names one.
func TestEnrollShUsesThePublicURL(t *testing.T) {
	inner := func() *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/enroll.sh?i=test-token", nil)
		req.Host = "cardo-flash:8080"
		return req
	}
	cfg := enrollConfig()
	cfg.PublicURL = "https://cardo.example.com"
	for name, tc := range map[string]struct {
		cfg      platform.Config
		settings enrollSettings
		want     string
	}{
		"config":   {cfg, nil, "SERVER_URL='https://cardo.example.com'"},
		"settings": {cfg, fakeSettingsStore{keyPublicURL: "https://flash.example.com/"}, "SERVER_URL='https://flash.example.com'"},
		"neither":  {enrollConfig(), nil, "SERVER_URL='http://cardo-flash:8080'"},
	} {
		rec := do(enrollMux(&recordingEnroller{}, tc.cfg, tc.settings), inner())
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", name, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s: script does not carry %s", name, tc.want)
		}
	}
}

func TestEnrollShScriptShape(t *testing.T) {
	script := EnrollScript(ScriptParams{
		ServerURL:  "https://cardo.example.com",
		ServerID:   "srv-id-1",
		Token:      "tok-1",
		Version:    "0.2.0",
		ReleaseURL: "https://example.invalid/releases",
	})
	for _, want := range []string{
		"'https://cardo.example.com'", // the server URL the machine binds to
		"'srv-id-1'",                  // the server id the machine binds to
		"'tok-1'",                     // the token, used once by the enroll run
		"'0.2.0'",                     // the same release the server runs
		"'https://example.invalid/releases'",
		"uname -s", "uname -m", // OS/arch detection
		"x86_64 | amd64", "aarch64 | arm64", "Linux) OS=linux", "Darwin) OS=darwin",
		"sha256_of", "checksum mismatch", // verified download
		"mktemp -d", `trap 'rm -rf "$TMP"' 0`, // no binary is left behind
		"</dev/null", // stdin stays off the binary (curl | sh)
		`${1+"$@"}`,  // extra flags pass through, set -u safe on bash 3.2
		`CARDO_FLASH_INVITE="$INVITE" "$TMP/cardo-flash" enroll --server "$SERVER_URL" --server-id "$SERVER_ID"`,
		`--me | --remove) "$TMP/cardo-flash" enroll "$@" </dev/null ;;`,
		"curl", "wget", "tar -xzf",
		`secure "$SERVER_URL" || die`, `secure "$BASE_URL" || die`, // https before any download
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script missing %q", want)
		}
	}
	// No jq, python, node or ruby: plain POSIX sh only (SPEC: Install - developer).
	lower := strings.ToLower(script)
	for _, forbidden := range []string{"jq", "python", "node", "ruby"} {
		if strings.Contains(lower, forbidden) {
			t.Errorf("script mentions %q; it must assume nothing but sh, curl/wget and tar", forbidden)
		}
	}
	if !strings.HasPrefix(script, "#!/bin/sh\n") {
		t.Error("script must start with #!/bin/sh")
	}
}

// The script refuses a plain-http server or release on another machine before it downloads
// anything: the enrollment carries the email and the hooks carry the ingest token.
func TestEnrollShRefusesPlainHTTPBeforeDownloading(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	for _, c := range []struct{ server, release string }{
		{"http://10.0.0.5:8080", "https://releases.example/cardo-flash"},
		{"https://cardo.example.com", "http://10.0.0.5/releases"},
	} {
		script := EnrollScript(ScriptParams{ServerURL: c.server, ServerID: "srv-1", Token: "tok", Version: "9.9.9", ReleaseURL: c.release})
		cmd := exec.Command(sh, "-s")
		cmd.Stdin = strings.NewReader(script)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Errorf("%s / %s: the script ran on, want a refusal", c.server, c.release)
		}
		if !strings.Contains(string(out), "plain http") || strings.Contains(string(out), "download failed") {
			t.Errorf("%s / %s: output = %q, want the plain-http refusal before any download", c.server, c.release, out)
		}
	}
}

// TestEnrollShRunsUnderShAndLeavesNoBinary is the real one-command flow at the script level: a
// fake release (a stub binary that records its arguments) is served from file://, the generated
// script runs under sh with an extra flag, and the temp tree must be gone afterwards.
func TestEnrollShRunsUnderShAndLeavesNoBinary(t *testing.T) {
	dist := t.TempDir()
	name := "cardo-flash_9.9.9_" + goos() + "_" + goarch()

	// The stub binary: what the release tarball carries. It records its argv and exits 0.
	stub := filepath.Join(dist, "cardo-flash")
	stubBody := "#!/bin/sh\nprintf '%s\\n' \"$@\" \"invite=${CARDO_FLASH_INVITE-}\" > \"$ARGS_OUT\"\n"
	if err := os.WriteFile(stub, []byte(stubBody), 0o755); err != nil {
		t.Fatal(err)
	}
	tarPath := filepath.Join(dist, name+".tar.gz")
	if out, err := exec.Command("tar", "-czf", tarPath, "-C", dist, "cardo-flash").CombinedOutput(); err != nil {
		t.Fatalf("tar: %v: %s", err, out)
	}
	raw, err := os.ReadFile(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if err := os.WriteFile(tarPath+".sha256", []byte(hex.EncodeToString(sum[:])+"  "+name+".tar.gz\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	script := EnrollScript(ScriptParams{
		ServerURL:  "https://cardo.example.com",
		ServerID:   "srv-id-2",
		Token:      "tok-2",
		Version:    "9.9.9",
		ReleaseURL: "file://" + dist,
	})
	scriptPath := filepath.Join(t.TempDir(), "enroll.sh")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	argsOut := filepath.Join(t.TempDir(), "args.txt")
	cmd := exec.Command("sh", scriptPath, "--email", "dev.person@example.org")
	cmd.Env = append(os.Environ(), "TMPDIR="+tmp, "ARGS_OUT="+argsOut)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sh enroll.sh: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "enrolling with https://cardo.example.com") {
		t.Errorf("script output missing the confirmation:\n%s", out)
	}
	args, err := os.ReadFile(argsOut)
	if err != nil {
		t.Fatalf("the stub binary never ran: %v", err)
	}
	for _, want := range []string{"enroll", "--server", "https://cardo.example.com", "--server-id", "srv-id-2", "--email", "dev.person@example.org", "invite=tok-2"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("enroll argv missing %q:\n%s", want, args)
		}
	}
	// The invite reaches the binary in its environment: a command line is visible to every user
	// of the machine through ps.
	if strings.Contains(string(args), "--token") {
		t.Errorf("the invite is on the binary's command line:\n%s", args)
	}
	// No binary is left behind: the temp tree holds nothing after the run.
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("temp dir not empty after the run: %v", entries)
	}
}

func TestEnrollPostValidatesTheTokenFirst(t *testing.T) {
	svc := &recordingEnroller{}
	mux := enrollMux(svc, enrollConfig(), nil)
	for name, body := range map[string]string{
		"wrong token": `{"email": "dev.person@example.org", "token": "nope", "app_version": "0.2.0"}`,
		"no token":    `{"email": "dev.person@example.org", "app_version": "0.2.0"}`,
	} {
		rec := do(mux, httptest.NewRequest(http.MethodPost, "/v1/enroll", strings.NewReader(body)))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "dev.person@example.org") {
			t.Errorf("%s: the refusal echoes the email: %s", name, rec.Body)
		}
	}
	if len(svc.calls) != 0 {
		t.Errorf("the use case ran %d times behind a refused token", len(svc.calls))
	}

	rec := do(mux, httptest.NewRequest(http.MethodPost, "/v1/enroll",
		strings.NewReader(`{"email": "dev.person@example.org", "token": "test-token", "app_version": "0.2.0"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("valid token: status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if len(svc.calls) != 1 {
		t.Errorf("use case calls = %d, want 1", len(svc.calls))
	}
	var got enrollResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.IngestToken != "ingest-secret-1" {
		t.Errorf("the enrollment answer does not carry the ingest token: %s", rec.Body)
	}
}

func TestEnrollPostRejectsBadShapeWithoutEchoing(t *testing.T) {
	svc := &recordingEnroller{err: enroll.ErrBadEmail}
	mux := enrollMux(svc, enrollConfig(), nil)
	rec := do(mux, httptest.NewRequest(http.MethodPost, "/v1/enroll",
		strings.NewReader(`{"email": "not-an-email", "token": "test-token"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "not-an-email") {
		t.Errorf("the refusal echoes the address: %s", rec.Body)
	}
	rec = do(mux, httptest.NewRequest(http.MethodPost, "/v1/enroll", strings.NewReader(`{`)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("broken JSON: status = %d, want 400", rec.Code)
	}
}

// TestEnrollHashesAtReceiptAndStoresNoEmail is the no-email sweep on the enrollment path: a real
// store, the real use case, the real hasher - and the database bytes must carry neither the
// address nor the token, while the row exists with the right server id.
func TestEnrollHashesAtReceiptAndStoresNoEmail(t *testing.T) {
	dir := t.TempDir()
	store, err := sqlite.Open(filepath.Join(dir, "cardo-flash.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	salt := strings.Repeat("ab12", 8)
	hasher, err := pseudonym.New(salt, "v1")
	if err != nil {
		t.Fatal(err)
	}
	cfg := enrollConfig()
	svc := enroll.New(store, platform.Clock{}, hasher, cfg.ServerID)
	mux := enrollMux(svc, cfg, store)

	rec := do(mux, httptest.NewRequest(http.MethodPost, "/v1/enroll",
		strings.NewReader(`{"email": "dev.person@example.org", "token": "test-token", "app_version": "0.2.0"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	var got struct {
		OK       bool   `json:"ok"`
		ServerID string `json:"server_id"`
		Name     string `json:"name"`
		Version  string `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	if !got.OK || got.ServerID != "test-server-id" || got.Version != "0.2.0" {
		t.Errorf("response = %+v, want the server's identity", got)
	}
	if strings.Contains(rec.Body.String(), "dev.person@example.org") || strings.Contains(rec.Body.String(), "test-token") {
		t.Errorf("response carries the email or the token: %s", rec.Body)
	}

	wantPseudo, err := hasher.Hash(testEmail)
	if err != nil {
		t.Fatal(err)
	}
	// Read the row back on a separate connection - the acceptance is "an enrollments row exists
	// with the right server_id", checked against the file as it is on disk.
	rawDB, err := sql.Open("sqlite", filepath.Join(dir, "cardo-flash.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	var row struct {
		Pseudonym  string
		ServerID   string
		AppVersion string
		Status     string
	}
	err = rawDB.QueryRow(`SELECT pseudonym, server_id, app_version, status FROM enrollments`).Scan(
		&row.Pseudonym, &row.ServerID, &row.AppVersion, &row.Status)
	if err != nil {
		t.Fatalf("read enrollment row: %v", err)
	}
	if row.Pseudonym != wantPseudo {
		t.Errorf("pseudonym = %q, want the salted hash %q", row.Pseudonym, wantPseudo)
	}
	if row.ServerID != "test-server-id" || row.AppVersion != "0.2.0" || row.Status != "active" {
		t.Errorf("row = %+v, want the server's id and the enroll command's version", row)
	}

	// Byte sweep: the address and the token are not anywhere in the database files.
	for _, f := range []string{"cardo-flash.db", "cardo-flash.db-wal", "cardo-flash.db-shm"} {
		raw, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			continue
		}
		for _, secret := range []string{"dev.person@example.org", "test-token"} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Errorf("%s contains %q", f, secret)
			}
		}
	}
}

// TestNothingButAnInviteEnrolls: the email is what the developer types, so a credential that
// works more than once would let anyone enroll as anyone and open that person's own page. A
// shared token left in an old config.json and an enroll_open row left in an old database must
// both enroll nothing.
func TestNothingButAnInviteEnrolls(t *testing.T) {
	svc := &recordingEnroller{}
	cfg := enrollConfig()
	cfg.EnrollToken = "old-shared-token"
	mux := enrollMux(svc, cfg, fakeSettingsStore{"enroll_open": "true"})
	for name, body := range map[string]string{
		"no token":         `{"email": "dev.person@example.org", "app_version": "0.2.0"}`,
		"old shared token": `{"email": "dev.person@example.org", "token": "old-shared-token", "app_version": "0.2.0"}`,
	} {
		rec := do(mux, httptest.NewRequest(http.MethodPost, "/v1/enroll", strings.NewReader(body)))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, rec.Code)
		}
	}
	rec := do(mux, httptest.NewRequest(http.MethodGet, "/enroll.sh?t=old-shared-token", nil))
	if strings.Contains(rec.Body.String(), "INVITE=") {
		t.Error("the old shared token still gets an enrollment script")
	}
	if len(svc.calls) != 0 {
		t.Errorf("%d enrollments recorded without an invite", len(svc.calls))
	}

	// One invite enrolls once.
	body := `{"email": "dev.person@example.org", "token": "test-token", "app_version": "0.2.0"}`
	if rec := do(mux, httptest.NewRequest(http.MethodPost, "/v1/enroll", strings.NewReader(body))); rec.Code != http.StatusOK {
		t.Fatalf("invite: status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if rec := do(mux, httptest.NewRequest(http.MethodPost, "/v1/enroll", strings.NewReader(body))); rec.Code != http.StatusUnauthorized {
		t.Errorf("the same invite again: status = %d, want 401", rec.Code)
	}
}

func TestHealthzCarriesTheSaltVersion(t *testing.T) {
	prober := &fakeProber{}
	cfg := enrollConfig()
	s := New(prober, nil, cfg, "0.2.0")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if !strings.Contains(rec.Body.String(), `"salt_version":"v1"`) {
		t.Errorf("healthz = %s, want the salt version for the enrollment gate", rec.Body)
	}
}

// goos/goarch map the Go runtime onto the release target names.
func goos() string {
	if runtime.GOOS == "darwin" {
		return "darwin"
	}
	return runtime.GOOS
}

func goarch() string {
	switch runtime.GOARCH {
	case "amd64", "arm64":
		return runtime.GOARCH
	}
	return runtime.GOARCH
}

// On a machine with wget and no curl, fetch() refuses an https address: wget has no option that
// refuses a redirect to plain http, and following one would let the release and its checksum be
// swapped together. A plain-http address (allowed only on this same machine) still uses wget.
// The same fetch() is in install.sh; scriptFetchRefusesWget runs both.
func TestScriptFetchRefusesWgetForHTTPS(t *testing.T) {
	script := EnrollScript(ScriptParams{ServerURL: "https://cardo.example.com", ServerID: "srv-1", Token: "tok", Version: "0.2.0", ReleaseURL: "https://example.invalid/releases"})
	scriptFetchRefusesWget(t, script, "fetch")
	root, err := os.ReadFile("../../../install.sh")
	if err != nil {
		t.Fatalf("read install.sh: %v", err)
	}
	scriptFetchRefusesWget(t, string(root), "fetch")
	scriptFetchRefusesWget(t, string(root), "fetch_stdout")
}

// scriptFetchRefusesWget cuts die() and the download helpers out of script and runs fn with a
// PATH that holds a fake wget and no curl.
func scriptFetchRefusesWget(t *testing.T, script, fn string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX sh")
	}
	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	var defs strings.Builder
	for _, name := range []string{"die", "fetch", "fetch_stdout", "wget_allowed"} {
		start := strings.Index(script, "\n"+name+"() {")
		if start < 0 {
			continue // the enroll script has no fetch_stdout or wget_allowed
		}
		end := strings.Index(script[start+1:], "\n}\n")
		if name == "die" {
			end = strings.Index(script[start+1:], "\n") // die is one line
			defs.WriteString(script[start+1:start+1+end] + "\n")
			continue
		}
		defs.WriteString(script[start+1:start+1+end] + "\n}\n")
	}
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "wget-ran")
	if err := os.WriteFile(filepath.Join(bin, "wget"), []byte("#!"+shPath+"\n: > '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(url string) (string, error) {
		cmd := exec.Command(shPath, "-c", defs.String()+fn+" '"+url+"' /dev/null")
		cmd.Env = []string{"PATH=" + bin}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	out, err := run("https://example.invalid/releases/VERSION")
	if err == nil || !strings.Contains(out, "curl is required") {
		t.Errorf("%s over https with only wget: err=%v out=%q, want it refused", fn, err, out)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Errorf("%s ran wget for an https address", fn)
	}
	if out, err := run("http://127.0.0.1:8080/VERSION"); err != nil {
		t.Errorf("%s over loopback http with wget: err=%v out=%q, want wget used", fn, err, out)
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Errorf("%s did not run wget for a loopback http address", fn)
	}
	_ = os.Remove(marker)
}
