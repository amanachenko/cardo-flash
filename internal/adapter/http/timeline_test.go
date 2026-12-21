package httpd

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// A hand entry is added and deleted, each change audited; a bad day or
// an empty title is refused. The timeline shows it with no judgement.
func TestTimelineHandEntries(t *testing.T) {
	e := newEnv(t)
	for _, f := range []map[string]string{{"day": "7 April", "title": "x"}, {"day": "2026-04-07", "title": " "}} {
		if rec := e.postForm("/api/timeline", f); rec.Code != 400 {
			t.Errorf("%v: status = %d, want 400", f, rec.Code)
		}
	}
	if rec := e.postForm("/api/timeline", map[string]string{"day": "2026-04-07", "title": "Team event", "note": "deploy checks"}); rec.Code != 303 {
		t.Fatalf("add: status = %d, want 303", rec.Code)
	}
	if rec := e.get("/timeline"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Team event") || !strings.Contains(rec.Body.String(), "no judgement") {
		t.Fatalf("timeline page: status %d, want the entry with no judgement", rec.Code)
	}
	var id string
	if err := e.store.DB().QueryRow(`SELECT id FROM timeline_entries`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if rec := e.postForm("/api/timeline/delete", map[string]string{"id": id}); rec.Code != 303 {
		t.Fatalf("delete: status = %d, want 303", rec.Code)
	}
	var n int
	if err := e.store.DB().QueryRow(`SELECT COUNT(*) FROM settings_audit WHERE key = 'timeline:' || ?`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("audit rows = %d, want 2 (added, deleted)", n)
	}
}

// The Timeline's own form returns to the Timeline; the back field accepts that one page and
// nothing else, so it cannot send the browser to another site.
func TestTimelineFormReturnsToTheTimelineOnly(t *testing.T) {
	e := newEnv(t)
	rec := e.postForm("/api/timeline", map[string]string{"day": "2026-04-07", "title": "Team event", "back": "/timeline"})
	if loc := rec.Header().Get("Location"); rec.Code != 303 || !strings.HasPrefix(loc, "/timeline?notice=") {
		t.Fatalf("back=/timeline: status %d, Location %q", rec.Code, loc)
	}
	if body := e.get("/timeline").Body.String(); !strings.Contains(body, `id="timelineAdd"`) || !strings.Contains(body, `name="back" value="/timeline"`) {
		t.Error("the live Timeline has no add form that returns to it")
	}
	for _, back := range []string{"https://example.com/", "//example.com", "/settings/../timeline"} {
		rec := e.postForm("/api/timeline", map[string]string{"day": "2026-04-07", "title": "x", "back": back})
		if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/settings") {
			t.Errorf("back=%q: Location %q, want /settings", back, loc)
		}
	}
}

// The "what we don't collect" page opens without the admin token.
func TestNotCollectedNeedsNoToken(t *testing.T) {
	e := newEnv(t)
	rec := e.raw(httptest.NewRequest("GET", "/not-collected", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Prompt text") {
		t.Fatalf("status %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), `data-nav="/settings"`) {
		t.Error("the page shows the admin navigation")
	}
}
