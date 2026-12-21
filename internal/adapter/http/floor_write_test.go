package httpd

import (
	"context"
	"strings"
	"testing"
)

// P0-1: the five-person minimum is enforced where it is written, not only where it is read.
func TestFloorWriteRefusesBelowFive(t *testing.T) {
	e := newEnv(t)
	for _, v := range []string{"3", "4", "0", "-1", "x"} {
		rec := e.postForm("/api/settings/floor", map[string]string{"min_group_size": v})
		if rec.Code != 400 {
			t.Errorf("min_group_size=%q: status = %d, want 400", v, rec.Code)
		}
	}
	var n int
	if err := e.store.DB().QueryRow(`SELECT COUNT(*) FROM settings_audit WHERE key = 'min_group_size'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("a refused floor still reached settings_audit (%d rows)", n)
	}
	if rec := e.postForm("/api/settings/floor", map[string]string{"min_group_size": "6"}); rec.Code != 303 {
		t.Errorf("min_group_size=6: status = %d, want 303", rec.Code)
	}
}

// Settings offers no field the server ignores: a saved pricing URL, git sync interval or org
// repository list changed nothing, so each is gone from the page, and posting one stores nothing.
func TestSettingsHasNoFieldTheServerIgnores(t *testing.T) {
	e := newEnv(t)
	page := e.get("/settings")
	if page.Code != 200 {
		t.Fatalf("/settings: status = %d", page.Code)
	}
	ignored := map[string]string{"pricing_url": "/api/settings/costs", "git_sync_minutes": "/api/settings/github", "org_repos": "/api/settings/artifacts"}
	for key, path := range ignored {
		if strings.Contains(page.Body.String(), `name="`+key+`"`) {
			t.Errorf("Settings still has a %s field", key)
		}
		e.postForm(path, map[string]string{key: "7"})
		var n int
		if err := e.store.DB().QueryRow(`SELECT COUNT(*) FROM settings WHERE key = ?`, key).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("posting %s stored it", key)
		}
	}
	if strings.Contains(page.Body.String(), "below three") {
		t.Error("Settings still says the floor can go below five")
	}
}

// Settings warns when the address developers would enroll with is plain http to another
// machine: enroll refuses it, so an invite sent with it would fail on every laptop.
func TestSettingsWarnsAboutAPlainHTTPAddress(t *testing.T) {
	e := newEnv(t)
	for url, warn := range map[string]bool{"http://10.0.0.5:8080": true, "https://cardo.example.com": false} {
		if err := e.store.Set(context.Background(), "public_url", url, "test"); err != nil {
			t.Fatal(err)
		}
		page := e.get("/settings").Body.String()
		if got := strings.Contains(page, `id="plainHTTP"`); got != warn {
			t.Errorf("public_url %s: warning shown = %v, want %v", url, got, warn)
		}
	}
}
