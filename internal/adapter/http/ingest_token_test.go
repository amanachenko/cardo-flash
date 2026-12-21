package httpd

// The ingest token travels in the URL only where Claude Code's HTTP hooks need it: /v1/hooks.
// OTLP always sends it as a header, so a ?k= on /v1/logs or /v1/metrics is refused, and a
// proxy's access log never holds a token that works there.

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/adapter/sqlite"
	"github.com/amanachenko/cardo-flash/internal/ingest"
	"github.com/amanachenko/cardo-flash/internal/platform"
	"github.com/amanachenko/cardo-flash/internal/platform/pseudonym"
)

func TestIngestTokenInTheURLOnlyOpensHooks(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "cardo-flash.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	hasher, err := pseudonym.New("0123456789abcdef0123456789abcdef", "v1")
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig()
	cfg.IngestToken = "ingest-k"
	s := New(store, ingest.New(store, store, platform.Clock{}, hasher), cfg, "test-version")

	send := func(path, contentType, body, bearer string) int {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	if code := send("/v1/hooks?k=ingest-k", "application/json", hookPayload, ""); code != http.StatusOK {
		t.Errorf("hook with ?k= = %d, want 200: the hook shape carries the token in its URL", code)
	}
	for _, path := range []string{"/v1/logs?k=ingest-k", "/v1/metrics?k=ingest-k"} {
		if code := send(path, "application/x-protobuf", "", ""); code != http.StatusUnauthorized {
			t.Errorf("%s with no header = %d, want 401: OTLP sends the token as a header", path, code)
		}
	}
	if code := send("/v1/logs", "application/x-protobuf", "", "ingest-k"); code == http.StatusUnauthorized {
		t.Error("/v1/logs with the bearer header was refused")
	}
}
