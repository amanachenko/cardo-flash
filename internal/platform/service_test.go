package platform

import (
	"strings"
	"testing"
)

func TestRenderSystemdUnitQuotesPathsWithSpaces(t *testing.T) {
	got := renderSystemdUnit("/opt/my tools/cardo-flash", "/var/lib/cardo data", "system")
	for _, want := range []string{
		`ExecStart="/opt/my tools/cardo-flash" serve --data-dir "/var/lib/cardo data"`,
		"Description=cardo-flash",
		"WantedBy=multi-user.target",
		// A root service is sandboxed: it writes only its data directory.
		"NoNewPrivileges=yes", "ProtectSystem=strict", "PrivateTmp=yes",
		`ReadWritePaths="/var/lib/cardo data"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("unit missing %q in:\n%s", want, got)
		}
	}
	if user := renderSystemdUnit("/bin/x", "/d", "user"); !strings.Contains(user, "WantedBy=default.target") || strings.Contains(user, "ProtectSystem") {
		t.Errorf("user unit wrong WantedBy, or carries settings only a system manager has:\n%s", user)
	}
}

func TestRenderSystemdUnitEscapesQuotes(t *testing.T) {
	got := renderSystemdUnit(`/opt/we"ird/cardo-flash`, `/opt/we"ird/data`, "system")
	if !strings.Contains(got, `ExecStart="/opt/we\"ird/cardo-flash"`) {
		t.Errorf("quote not escaped:\n%s", got)
	}
}

func TestRenderLaunchdPlistKeepsSpacesAndEscapesXML(t *testing.T) {
	got := renderLaunchdPlist(
		"/Users/John Smith/Apps/cardo&flash",
		"/Users/John Smith/cardo data",
		"com.cardo-flash.server",
	)
	for _, want := range []string{
		"<string>/Users/John Smith/Apps/cardo&amp;flash</string>",
		"<string>/Users/John Smith/cardo data</string>",
		"<string>com.cardo-flash.server</string>",
		"<key>ProgramArguments</key>",
		"<key>RunAtLoad</key>",
		"/Users/John Smith/cardo data/service.log",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plist missing %q in:\n%s", want, got)
		}
	}
	// A path with spaces is one array element, never split: exactly one string holds the binary.
	if n := strings.Count(got, "/Users/John Smith/Apps/cardo&amp;flash"); n != 1 {
		t.Errorf("binary path appears %d times, want 1", n)
	}
}
