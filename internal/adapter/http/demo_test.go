package httpd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDemoSwitchRoutesOnlyOwnerPageViews(t *testing.T) {
	tag := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(name)) })
	}
	token := TokenSource(func(context.Context) string { return "admintok" })
	h := DemoSwitch(tag("live"), map[string]http.Handler{"rollout": tag("demo"), "spend": tag("spend")}, []string{"rollout", "spend"}, token)

	do := func(method, path string, demoCookie bool) string {
		r := httptest.NewRequest(method, path, nil)
		if demoCookie {
			r.AddCookie(&http.Cookie{Name: demoCookieName, Value: "rollout"})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Body.String()
	}
	for _, c := range []struct {
		method, path string
		cookie       bool
		want         string
	}{
		{"GET", "/", false, "live"},
		{"GET", "/", true, "demo"},
		{"GET", "/artifacts", true, "demo"},
		{"GET", "/api/overview", true, "demo"},
		{"POST", "/api/settings/server", true, "live"},
		{"POST", "/api/settings/overview", true, "demo"},
		{"POST", "/api/settings/overview", false, "live"},
		{"POST", "/v1/hooks", true, "live"},
		{"GET", "/healthz", true, "live"},
		{"GET", "/enroll.sh", true, "live"},
		{"GET", "/login", true, "live"},
		{"GET", "/me", true, "live"},
		{"GET", "/api/me", true, "live"},
	} {
		if got := do(c.method, c.path, c.cookie); got != c.want {
			t.Errorf("%s %s cookie=%v: got %s, want %s", c.method, c.path, c.cookie, got, c.want)
		}
	}
}

func TestDemoToggleNeedsTheAdminToken(t *testing.T) {
	token := TokenSource(func(context.Context) string { return "admintok" })
	h := DemoSwitch(http.NotFoundHandler(), map[string]http.Handler{"rollout": http.NotFoundHandler(), "spend": http.NotFoundHandler()}, []string{"rollout", "spend"}, token)

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/demo?on=1", nil))
	if w.Code != http.StatusUnauthorized || len(w.Result().Cookies()) != 0 {
		t.Fatalf("anonymous toggle: code %d cookies %v", w.Code, w.Result().Cookies())
	}

	r := httptest.NewRequest("GET", "/demo?on=1", nil)
	r.AddCookie(&http.Cookie{Name: adminCookieName, Value: "admintok"})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	cs := w.Result().Cookies()
	if w.Code != http.StatusSeeOther || len(cs) != 1 || cs[0].Value != "rollout" || !cs[0].HttpOnly {
		t.Fatalf("admin toggle on: code %d cookies %v", w.Code, cs)
	}

	r = httptest.NewRequest("GET", "/demo?on=0", nil)
	r.AddCookie(&http.Cookie{Name: adminCookieName, Value: "admintok"})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if cs := w.Result().Cookies(); len(cs) != 1 || cs[0].MaxAge >= 0 {
		t.Fatalf("admin toggle off must expire the cookie: %v", cs)
	}
}

func TestDemoSwitchPicksANamedDataset(t *testing.T) {
	tag := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(name)) })
	}
	token := TokenSource(func(context.Context) string { return "admintok" })
	h := DemoSwitch(tag("live"), map[string]http.Handler{"rollout": tag("rollout"), "spend": tag("spend")},
		[]string{"rollout", "spend"}, token)

	r := httptest.NewRequest("GET", "/demo?on=spend&back=/spend", nil)
	r.AddCookie(&http.Cookie{Name: adminCookieName, Value: "admintok"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	cs := w.Result().Cookies()
	if len(cs) != 1 || cs[0].Value != "spend" || w.Header().Get("Location") != "/spend" {
		t.Fatalf("pick spend: cookies %v location %q", cs, w.Header().Get("Location"))
	}
	for cookie, want := range map[string]string{"spend": "spend", "rollout": "rollout", "1": "rollout", "nope": "live"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(&http.Cookie{Name: demoCookieName, Value: cookie})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Body.String() != want {
			t.Errorf("cookie %q: got %s, want %s", cookie, w.Body.String(), want)
		}
	}

	// An unknown name or an off-site back link clears the cookie and goes home.
	r = httptest.NewRequest("GET", "/demo?on=nope&back=//evil.example.com", nil)
	r.AddCookie(&http.Cookie{Name: adminCookieName, Value: "admintok"})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if cs := w.Result().Cookies(); len(cs) != 1 || cs[0].MaxAge >= 0 || w.Header().Get("Location") != "/" {
		t.Fatalf("unknown dataset: cookies %v location %q", cs, w.Header().Get("Location"))
	}

	// A browser reads "/\host" and "/<tab>/host" as "//host", so those back links go home too.
	for _, back := range []string{"/%5Cevil.example.com", "/%09/evil.example.com", "/%0A/evil.example.com"} {
		r = httptest.NewRequest("GET", "/demo?on=spend&back="+back, nil)
		r.AddCookie(&http.Cookie{Name: adminCookieName, Value: "admintok"})
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if loc := w.Header().Get("Location"); loc != "/" {
			t.Errorf("back=%s: Location %q, want /", back, loc)
		}
	}
}
