package httpd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	// A real store pairs the two adapters exactly as cmd wires them: /healthz must answer ok
	// only after a genuine SQLite write/read. The dependency rule binds internal/app and
	// internal/domain, not test files of one adapter.
	"github.com/amanachenko/cardo-flash/internal/adapter/sqlite"
	"github.com/amanachenko/cardo-flash/internal/platform"
)

type fakeProber struct {
	err   error
	calls int
}

func (f *fakeProber) ProbeWriteRead(ctx context.Context) error {
	f.calls++
	return f.err
}

func testConfig() platform.Config {
	return platform.Config{Bind: "127.0.0.1", Port: 8080, ServerID: "test-server-id"}
}

func TestHealthzProvesRealWriteRead(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "cardo-flash.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	s := New(store, nil, testConfig(), "test-version")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body)
	}
	var got struct {
		OK       bool   `json:"ok"`
		DB       string `json:"db"`
		ServerID string `json:"server_id"`
		Version  string `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	if !got.OK || got.DB != "rw" {
		t.Errorf("healthz = %+v, want ok with db=rw", got)
	}
	if got.ServerID != "test-server-id" || got.Version != "test-version" {
		t.Errorf("healthz = %+v, want server id and version", got)
	}
}

// A burst of /healthz calls writes to the database once: a probe that just passed answers for
// the calls right after it.
func TestHealthzProbesAtMostOnceASecond(t *testing.T) {
	prober := &fakeProber{}
	s := New(prober, nil, testConfig(), "test-version")
	for i := 0; i < 20; i++ {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("call %d: status = %d, want 200", i, rec.Code)
		}
	}
	if prober.calls != 1 {
		t.Errorf("probe called %d times for 20 calls in a burst, want 1", prober.calls)
	}
}

func TestHealthzProbeFailureIs500(t *testing.T) {
	prober := &fakeProber{err: errors.New("disk on fire")}
	s := New(prober, nil, testConfig(), "test-version")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	var got struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	if got.OK || !strings.Contains(got.Error, "disk on fire") {
		t.Errorf("healthz = %+v, want ok:false with the error", got)
	}
	if prober.calls != 1 {
		t.Errorf("probe called %d times, want 1", prober.calls)
	}
}

// New alone serves no page route;
// RegisterUI owns "/" and renders the overview there.
func TestRootIsOwnedByTheUISurface(t *testing.T) {
	s := New(&fakeProber{}, nil, testConfig(), "test-version")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 without RegisterUI", rec.Code)
	}
}
