package httpd

// The Overview layout is a server-side setting: the default renders the fixed Overview, a saved
// layout survives a reload (it is read from the settings table on every page), an unknown widget
// is refused, and every write is POST + admin token.

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/ui"
)

func (e *env) postJSON(path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: adminCookieName, Value: testToken})
	e.mux.ServeHTTP(rec, req)
	return rec
}

var dataW = regexp.MustCompile(`data-w="([^"]+)" data-size="([SML])"`)

func widgetOrder(page string) []string {
	var out []string
	for _, m := range dataW.FindAllStringSubmatch(page, -1) {
		out = append(out, m[1]+":"+m[2])
	}
	return out
}

func TestOverviewLayoutSavesAndSurvivesReload(t *testing.T) {
	e := newEnv(t)
	e.seedFull()

	page := mustPage(t, e, "/?week="+string(testWeek))
	got := strings.Join(widgetOrder(page), " ")
	want := "stories:L measure-multiples:L changed:L top-artifacts:L"
	if got != want {
		t.Fatalf("default layout = %s\nwant %s", got, want)
	}
	// The eight numbers are one row of small charts, each opening its own page: the Numbers page
	// is gone, and its old link lands on the Overview at the same week.
	for _, k := range []string{"active", "sessions", "commits", "prs", "cpc", "failed", "loops"} {
		if !strings.Contains(page, `<a class="multiple" href="/measure/`+k+`?week=`+string(testWeek)+`"`) {
			t.Errorf("the Overview's numbers have no link to /measure/%s", k)
		}
	}
	if !strings.Contains(page, `<a class="multiple" href="/spend?week=`+string(testWeek)+`"`) {
		t.Error("spend's small chart does not open Spend")
	}
	if strings.Contains(page, `data-nav="/numbers"`) {
		t.Error("the menu still lists Numbers")
	}
	if rec := e.get("/numbers?week=" + string(testWeek)); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/?week="+string(testWeek) {
		t.Errorf("/numbers: status %d, Location %q; want the Overview at the same week", rec.Code, rec.Header().Get("Location"))
	}

	layout := `[{"id":"m.spend","size":"L"},{"id":"spend-by-model","size":"M"},{"id":"cache-hit","size":"S"},{"id":"adoption-funnel","size":"S"},{"id":"m.active","size":"S"}]`
	rec := e.postJSON("/api/settings/overview", `{"overview_layout":`+jsonString(layout)+`}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("save layout: %d %s", rec.Code, rec.Body.String())
	}
	page = mustPage(t, e, "/?week="+string(testWeek))
	got = strings.Join(widgetOrder(page), " ")
	if got != "m.spend:L spend-by-model:M cache-hit:S adoption-funnel:S m.active:S" {
		t.Fatalf("saved layout after reload = %s", got)
	}
	if !strings.Contains(page, `class="wgrid"`) {
		t.Fatal("S/M widgets are not in the widget grid")
	}

	for _, bad := range []string{
		`[{"id":"no-such-widget","size":"M"}]`,
		`[{"id":"insights","size":"S"}]`,
		`[{"id":"cache-hit","size":"S"},{"id":"cache-hit","size":"M"}]`,
		`not json`,
	} {
		if rec := e.postJSON("/api/settings/overview", `{"overview_layout":`+jsonString(bad)+`}`); rec.Code != http.StatusBadRequest {
			t.Errorf("layout %s: status %d, want 400", bad, rec.Code)
		}
	}

	// A GET cannot write, and without the token nothing is written.
	if rec := e.get("/api/settings/overview"); rec.Code == http.StatusOK {
		t.Errorf("GET /api/settings/overview = %d, want a refusal", rec.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/settings/overview", strings.NewReader(`{"overview_layout":"default"}`))
	req.Header.Set("Content-Type", "application/json")
	if rec := e.raw(req); rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated save = %d, want 401", rec.Code)
	}

	// "default" resets.
	if rec := e.postJSON("/api/settings/overview", `{"overview_layout":"default"}`); rec.Code != http.StatusOK {
		t.Fatalf("reset: %d", rec.Code)
	}
	if got := strings.Join(widgetOrder(mustPage(t, e, "/?week="+string(testWeek))), " "); got != want {
		t.Fatalf("after reset = %s", got)
	}
}

func jsonString(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`
}

// Every widget in the registry renders at every size it allows, on a seeded and an empty store,
// without a template error and with its definition on the page.
func TestEveryWidgetRendersAtEverySize(t *testing.T) {
	for _, seeded := range []bool{true, false} {
		e := newEnv(t)
		if seeded {
			e.seedFull()
		}
		for _, size := range []string{"S", "M", "L"} {
			var items []string
			for _, g := range ui.Gallery() {
				for _, s := range g.Sizes {
					if string(s) == size {
						items = append(items, `{"id":"`+g.ID+`","size":"`+size+`"}`)
					}
				}
			}
			layout := "[" + strings.Join(items, ",") + "]"
			if rec := e.postJSON("/api/settings/overview", `{"overview_layout":`+jsonString(layout)+`}`); rec.Code != http.StatusOK {
				t.Fatalf("save %s: %d %s", size, rec.Code, rec.Body.String())
			}
			page := mustPage(t, e, "/?week="+string(testWeek))
			if strings.Contains(page, "render error") || strings.Contains(page, "ZgotmplZ") {
				i := strings.Index(page, "ZgotmplZ")
				if i < 0 {
					i = strings.Index(page, "render error")
				}
				t.Fatalf("seeded=%v size %s: broken render near %q", seeded, size, page[max(0, i-300):min(len(page), i+100)])
			}
			if seeded && len(widgetOrder(page)) != len(items) {
				t.Errorf("size %s: %d widgets on the page, want %d", size, len(widgetOrder(page)), len(items))
			}
		}
	}
}
