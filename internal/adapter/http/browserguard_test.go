package httpd

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/web"
)

// TestBrowserGuardSetsThePolicyAndRefusesCrossSitePosts: every answer carries the
// Content-Security-Policy, and a browser's cross-site POST never reaches a handler, while a
// caller that is not a browser (Claude Code's hooks, curl) still gets through.
func TestBrowserGuardSetsThePolicyAndRefusesCrossSitePosts(t *testing.T) {
	reached := 0
	h := BrowserGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached++ }))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{"script-src 'self'", "connect-src 'self'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("Content-Security-Policy %q lacks %q", csp, want)
		}
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("no nosniff header")
	}

	cross := httptest.NewRequest(http.MethodPost, "/api/settings/server", strings.NewReader("public_url=https://evil.example"))
	cross.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, cross)
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-site POST: status = %d, want 403", rec.Code)
	}

	before := reached
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1/hooks", strings.NewReader("{}")))
	if reached != before+1 {
		t.Error("a POST with no browser headers (a hook) was refused")
	}
}

// TestPagesRunNoInlineScript: the policy allows scripts from files on this server only, so an
// inline <script> or an on...= attribute would silently stop working. None may exist, in the
// templates or in the HTML the handlers write themselves.
func TestPagesRunNoInlineScript(t *testing.T) {
	inlineScript := regexp.MustCompile(`<script(\s[^>]*)?>`)
	handlerAttr := regexp.MustCompile(`\son[a-z]+\s*=\s*["']`)
	check := func(name, text string) {
		for _, m := range inlineScript.FindAllString(text, -1) {
			if !strings.Contains(m, "src=") {
				t.Errorf("%s: inline script %q", name, m)
			}
		}
		if m := handlerAttr.FindString(text); m != "" {
			t.Errorf("%s: inline event handler %q", name, m)
		}
	}
	_ = fs.WalkDir(web.FS, "templates", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := fs.ReadFile(web.FS, path)
		check(path, string(b))
		return nil
	})
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
			b, _ := os.ReadFile(e.Name())
			check(e.Name(), string(b))
		}
	}
}
