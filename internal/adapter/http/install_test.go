package httpd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/platform"
)

func TestInstallShIsServedWithoutATokenAndCarriesTheReleaseURL(t *testing.T) {
	s := New(nil, nil, platform.Config{ReleaseURL: "http://127.0.0.1:19090"}, "test")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/install.sh", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/x-shellscript") {
		t.Fatalf("content-type = %q", ct)
	}
	body, _ := io.ReadAll(rec.Body)
	text := string(body)
	if !strings.Contains(text, "http://127.0.0.1:19090") {
		t.Fatalf("install.sh does not carry the server release URL:\n%s", firstLines(text, 12))
	}
	if !strings.Contains(text, "cardo-flash installer") {
		t.Fatalf("install.sh shape changed:\n%s", firstLines(text, 12))
	}
}

func TestEmbeddedInstallShMatchesTheRepositoryCopy(t *testing.T) {
	root, err := os.ReadFile("../../../install.sh")
	if err != nil {
		t.Fatalf("read repository install.sh: %v", err)
	}
	if string(root) != installScript {
		t.Fatal("internal/adapter/http/install.sh is stale: copy install.sh to the http package before building")
	}
}

func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

// A release URL that would break out of the installer's double quotes is left out: the served
// script stays unstamped and refuses to run, rather than running what the URL carried.
func TestInstallShRefusesAReleaseURLThatIsNotSafeInTheScript(t *testing.T) {
	for _, bad := range []string{`https://r.example/$(id)`, `https://r.example/"; id; "`, "https://r.example/a b", "https://r.example/`id`"} {
		s := New(nil, nil, platform.Config{ReleaseURL: bad}, "test")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/install.sh", nil))
		text := rec.Body.String()
		if strings.Contains(text, bad) {
			t.Errorf("install.sh carries %q", bad)
		}
		if !strings.Contains(text, `BASE_URL="${CARDO_FLASH_BASE_URL:-__CARDO_FLASH_RELEASE_URL__}"`) {
			t.Errorf("with %q the installer is not left unstamped", bad)
		}
	}
}
