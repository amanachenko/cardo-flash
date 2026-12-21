package httpd

import (
	"reflect"
	"testing"

	"github.com/amanachenko/cardo-flash/web"
)

// Every crumb part but the page itself opens its page: on /artifacts/command/deploy-check,
// "artifacts" opens the list and "command" the list filtered to commands.
func TestCrumbPartsLinkToTheirPages(t *testing.T) {
	cases := map[string][]web.CrumbLink{
		"artifacts / command / deploy-check": {
			{Text: "artifacts", Href: "/artifacts"},
			{Text: "command", Href: "/artifacts?filter=all&q=command"},
			{Text: "deploy-check"},
		},
		"overview / sessions": {{Text: "overview", Href: "/"}, {Text: "sessions"}},
		"spend":               {{Text: "spend"}},
	}
	for crumb, want := range cases {
		if got := crumbLinks(crumb); !reflect.DeepEqual(got, want) {
			t.Errorf("crumbLinks(%q) = %+v, want %+v", crumb, got, want)
		}
	}
}

// The picker is the demo marker: a seeded organization reads "Invented data · Acme", imported
// history stays "Demo · …".
func TestDemoPickerSaysInventedData(t *testing.T) {
	if got := demoLabel(DemoChoice{Name: "acme", Title: "Acme: one quarter"}); got != "Invented data · Acme" {
		t.Errorf("acme label = %q", got)
	}
	if got := demoLabel(DemoChoice{Name: "transcripts", Title: "Imported history"}); got != "Demo · Imported history" {
		t.Errorf("transcripts label = %q", got)
	}
}
