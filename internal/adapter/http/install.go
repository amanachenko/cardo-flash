// GET /install.sh is the admin's one command. The script is embedded so the server stays one
// static binary; the release URL baked into the copy is replaced with the URL this server was
// started with, so the script downloads the same artifacts the server came from.
package httpd

import (
	_ "embed"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// installScript is a byte-for-byte copy of the repository's install.sh. The test in
// install_test.go keeps the two equal; scripts/release.sh refreshes the copy before building.
//
//go:embed install.sh
var installScript string

// defaultInstallReleaseURL is the placeholder install.sh carries before the server substitutes
// its own release host. A development build with no ReleaseURL leaves it in place, so the served
// installer refuses to guess and tells the admin what to set.
const defaultInstallReleaseURL = "__CARDO_FLASH_RELEASE_URL__"

// safeReleaseURL is a release location the installer can carry inside double quotes: an http(s)
// or file address with no quote, "$", backquote, backslash or space. Anything else is left out, and the
// served installer stays unstamped, so it refuses to run and says what to set.
var safeReleaseURL = regexp.MustCompile(`^(https?|file)://[A-Za-z0-9._~:/%+=&?-]+$`)

// installSh serves the installer. It is intentionally tokenless: the admin runs it on the
// machine that will host the server, and it only needs the release artifacts.
func (s *Server) installSh(w http.ResponseWriter, r *http.Request) {
	script := installScript
	if s.cfg.ReleaseURL != "" && safeReleaseURL.MatchString(s.cfg.ReleaseURL) {
		script = strings.Replace(script, defaultInstallReleaseURL, s.cfg.ReleaseURL, 1)
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, script)
}
