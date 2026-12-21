package httpd

// Invented time works only in demo mode, and demo mode never goes through HTTP: `cardo-flash demo
// seed` sets the pipeline's clock in-process. Over the network a hook event's time is always the
// receive time, whatever the sender claims, or anyone on the network could backdate events. Cardo's
// made-up generator sends its invented time in X-Cardo-Made-Up-Time; this server must ignore it.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/adapter/sqlite"
	"github.com/amanachenko/cardo-flash/internal/ingest"
	"github.com/amanachenko/cardo-flash/internal/platform"
	"github.com/amanachenko/cardo-flash/internal/platform/pseudonym"
)

func TestHooksEndpointNeverTakesTheSendersTime(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "cardo-flash.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	hasher, err := pseudonym.New("0123456789abcdef0123456789abcdef", "v1")
	if err != nil {
		t.Fatal(err)
	}
	s := New(store, ingest.New(store, store, platform.Clock{}, hasher), testConfig(), "test-version")

	backdated := time.Now().AddDate(0, -2, 0)
	body := `{"session_id":"sess-backdate","hook_event_name":"UserPromptSubmit","timestamp":"` +
		backdated.Format(time.RFC3339) + `","time":` + "1700000000" + `}`
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Cardo-Made-Up-Time", strconv.FormatInt(backdated.UnixNano(), 10))
	req.Header.Set("Date", backdated.UTC().Format(http.TimeFormat))
	before := time.Now().Unix()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var started int64
	if err := store.DB().QueryRowContext(context.Background(),
		`SELECT started_at FROM sessions WHERE session_id = 'sess-backdate'`).Scan(&started); err != nil {
		t.Fatal(err)
	}
	if started < before {
		t.Fatalf("hook stored at %d, before it was received (%d): the sender backdated it", started, before)
	}
}
