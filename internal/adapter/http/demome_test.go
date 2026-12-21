package httpd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/ui"
)

// /demo/me is the private page of the invented person an invented demo names. Live data and an
// imported-transcripts demo have no such page (there a person's page opens only with their own
// link), and it needs the admin token like every other owner page.
func TestDemoMeOnlyOnAnInventedDemo(t *testing.T) {
	e := newEnv(t)
	if err := e.store.Set(context.Background(), ui.KeyDemoMe, testPseudo, "test"); err != nil {
		t.Fatal(err)
	}
	rewire := func(d DemoInfo) {
		e.demo = d
		e.mux = http.NewServeMux()
		e.wire()
	}
	if rec := e.get("/demo/me"); rec.Code != http.StatusNotFound {
		t.Errorf("live: status %d, want 404", rec.Code)
	}
	if body := e.get("/").Body.String(); strings.Contains(body, `data-nav="/demo/me"`) {
		t.Error("live: the menu points at /demo/me")
	}
	rewire(DemoInfo{Active: true, Name: "transcripts", Title: "Imported history"})
	if rec := e.get("/demo/me"); rec.Code != http.StatusNotFound {
		t.Errorf("transcripts demo: status %d, want 404", rec.Code)
	}
	rewire(DemoInfo{Active: true, Invented: true, Name: "acme", Title: "Acme"})
	rec := e.get("/demo/me")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "one invented engineer") || !strings.Contains(body, `data-me-key="sessions"`) {
		t.Fatalf("invented demo: status %d, want the filled page", rec.Code)
	}
	if !strings.Contains(body, `id="me-cost" value="cost" checked`) || !strings.Contains(body, "Tokens at session start") {
		t.Error("invented demo: the page does not open on the switch over the person's own lines")
	}
	if strings.Contains(body, `id="meStatus"`) || strings.Contains(body, "Who opened this page") {
		t.Error("invented demo: the page still waits for a link token or lists opens")
	}
	if body := e.get("/").Body.String(); !strings.Contains(body, `data-nav="/demo/me"`) {
		t.Error("invented demo: Your page does not point at /demo/me")
	}
	if rec := e.raw(httptest.NewRequest(http.MethodGet, "/demo/me", nil)); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token: status %d, want 401", rec.Code)
	}
}
