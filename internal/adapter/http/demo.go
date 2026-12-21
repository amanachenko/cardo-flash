package httpd

// Demo mode: the owner can switch the screens to a read-only demo database. There may be several:
// demo.db filled by `cardo-flash import` from Claude Code transcripts ("transcripts"), and one
// demo-<scenario>.db per invented organization from `cardo-flash demo seed`. Live telemetry,
// enrollment, login, writes and the private /me page never leave the live database; only the
// owner's page views are routed.

import (
	"net/http"
	"net/url"
	"strings"
)

const demoCookieName = "cf_demo"

// demoLayoutPath is the Overview layout's save endpoint (Settings group "overview").
const demoLayoutPath = "/api/settings/overview"

// DemoChoice is one demo dataset the owner can switch to.
type DemoChoice struct {
	Name  string // "transcripts" or a scenario name
	Title string // what the picker shows
}

// DemoInfo tells a UI stack about demo mode. The live stack lists the Choices; a demo stack is
// Active, names its own dataset (Name, Title, Invented), reads the admin token from the live stack
// (Token) and reports the size of its own database file (DBPath).
type DemoInfo struct {
	Available bool
	Choices   []DemoChoice
	Active    bool
	Name      string
	Title     string
	Invented  bool
	Token     TokenSource
	DBPath    string
	// Design reads the server-wide look from the live database: a demo shows its own data in
	// the design the admin chose, since Settings writes never go to a demo.
	Design func() string
}

// DemoSwitch routes the owner's page views to the demo dataset the demo cookie names, and serves
// GET /demo?on=<name>|1|0 to set or clear it (1 picks the first dataset, kept for old links).
// token is the live admin token source: switching requires the admin, exactly like the pages.
// order lists the dataset names as the picker shows them.
func DemoSwitch(live http.Handler, demos map[string]http.Handler, order []string, token TokenSource) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/demo" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			if !adminAuthorized(r, token(r.Context())) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="cardo-flash"`)
				http.Error(w, "admin token required", http.StatusUnauthorized)
				return
			}
			c := &http.Cookie{Name: demoCookieName, Path: "/", HttpOnly: true,
				Secure: requestHTTPS(r), SameSite: http.SameSiteStrictMode}
			on := r.URL.Query().Get("on")
			if on == "1" && len(order) > 0 {
				on = order[0]
			}
			if _, ok := demos[on]; ok {
				c.Value = on
			} else {
				c.MaxAge = -1
			}
			http.SetCookie(w, c)
			back := "/"
			if ref := r.URL.Query().Get("back"); localPath(ref) {
				back = ref
			}
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		if name := demoRouted(r); name != "" {
			if h, ok := demos[name]; ok {
				h.ServeHTTP(w, r)
				return
			}
			if name == "1" && len(order) > 0 { // a cookie set before datasets had names
				demos[order[0]].ServeHTTP(w, r)
				return
			}
		}
		live.ServeHTTP(w, r)
	})
}

// demoRouted returns the dataset a request's page view goes to, or "" for live. Every write stays
// on the live database, and so does everything a developer machine or a personal link calls.
//
// The one write a demo takes is its own Overview layout: arranging the widgets while looking at a
// demo arranges that demo's page, never the live one.
func demoRouted(r *http.Request) string {
	c, err := r.Cookie(demoCookieName)
	if err != nil || c.Value == "" {
		return ""
	}
	if r.Method == http.MethodPost && r.URL.Path == demoLayoutPath {
		return c.Value
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return ""
	}
	p := r.URL.Path
	switch p {
	case "/healthz", "/install.sh", "/enroll.sh", "/login", "/me", "/api/me":
		return ""
	}
	if strings.HasPrefix(p, "/v1/") {
		return ""
	}
	return c.Value
}

// localPath is a path on this server: it starts with one slash and names no host. A browser
// reads "//host", "/\host" and "/<tab>/host" alike as another site, so a backslash or any
// control character refuses the target too.
func localPath(ref string) bool {
	if !strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "//") {
		return false
	}
	for _, c := range ref {
		if c < 0x20 || c == 0x7f || c == '\\' {
			return false
		}
	}
	u, err := url.Parse(ref)
	return err == nil && u.Scheme == "" && u.Host == ""
}
