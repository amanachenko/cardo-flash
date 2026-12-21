package ui

import (
	"context"
	"strings"
	"testing"
)

// The default layout opens with the story feed, then the eight numbers as one row of small
// charts, what changed, the week's artifacts — in the fixed containers.
func TestDefaultLayoutOpensWithStories(t *testing.T) {
	var ws []Widget
	for _, it := range DefaultLayout() {
		d, ok := byID(it.ID)
		if !ok {
			t.Fatalf("default widget %q not in the registry", it.ID)
		}
		if !d.Allows(it.Size) {
			t.Fatalf("default widget %q cannot be %s", it.ID, it.Size)
		}
		kind := "chart"
		if strings.HasPrefix(it.ID, "m.") {
			kind = "measure"
		}
		ws = append(ws, Widget{ID: it.ID, Size: it.Size, Kind: kind})
	}
	var got []string
	for _, r := range Runs(ws) {
		ids := make([]string, 0, len(r.Items))
		for _, w := range r.Items {
			ids = append(ids, w.ID)
		}
		got = append(got, r.Kind+"#"+r.ID+"("+strings.Join(ids, ",")+")")
	}
	want := "bare#(stories) bare#(measure-multiples) bare#(changed) bare#(top-artifacts)"
	if strings.Join(got, " ") != want {
		t.Fatalf("runs = %s\nwant %s", strings.Join(got, " "), want)
	}
}

func TestParseLayoutRefusesWhatCannotBeDrawn(t *testing.T) {
	if items, err := ParseLayout(""); err != nil || len(items) != len(DefaultLayout()) {
		t.Fatalf("empty layout = %v, %v; want the default", items, err)
	}
	if items, err := ParseLayout(`[{"id":"cache-hit"}]`); err != nil || items[0].Size != SizeL {
		t.Fatalf("missing size = %v, %v; want the largest allowed", items, err)
	}
	var many []string
	for i := 0; i <= maxLayoutItems; i++ {
		many = append(many, `{"id":"cache-hit","size":"S"}`)
	}
	for _, bad := range []string{
		`[{"id":"nope","size":"M"}]`,
		`[{"id":"changed","size":"S"}]`,
		`[{"id":"m.spend","size":"M"},{"id":"m.spend","size":"S"}]`,
		`{"id":"m.spend"}`,
		"[" + strings.Join(many, ",") + "]",
	} {
		if _, err := ParseLayout(bad); err == nil {
			t.Errorf("ParseLayout(%.60s) accepted", bad)
		}
	}
	// A broken stored value never blanks the page: the default is drawn instead.
	if got := savedLayout(context.Background(), mapSettings{KeyOverviewLayout: "[{bad"}); len(got) != len(DefaultLayout()) {
		t.Fatalf("broken stored layout = %v, want the default", got)
	}
	if got := LayoutJSON([]LayoutItem{{ID: "cache-hit", Size: SizeS}}); got != `[{"id":"cache-hit","size":"S"}]` {
		t.Fatalf("canonical JSON = %s", got)
	}
}

func TestEveryRegistryWidgetHasADefinitionAndSizes(t *testing.T) {
	seen := map[string]bool{}
	for _, g := range Gallery() {
		if seen[g.ID] {
			t.Errorf("widget %q registered twice", g.ID)
		}
		seen[g.ID] = true
		if g.Title == "" || g.Def == "" || g.Icon == "" || len(g.Sizes) == 0 {
			t.Errorf("widget %q lacks a title, definition, icon or size", g.ID)
		}
	}
}

func TestToolLabelFoldsUnnamedMCPServers(t *testing.T) {
	named := map[string]bool{"github": true}
	for in, want := range map[string]string{
		"Bash":                       "Bash",
		"mcp__github__create_pr":     "mcp: github",
		"mcp__plugin_acme_github__x": "mcp: github",
		"mcp__private-thing__do":     "mcp: other",
		"mcp__":                      "mcp: other",
	} {
		if got := toolLabel(in, named); got != want {
			t.Errorf("toolLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

type mapSettings map[string]string

func (m mapSettings) Get(_ context.Context, k string) (string, error) { return m[k], nil }
