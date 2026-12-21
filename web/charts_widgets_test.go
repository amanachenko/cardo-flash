package web

import (
	"math"
	"strings"
	"testing"
)

// The widget charts draw a mark per value with its value in a <title>, and a below-floor heatmap
// cell is drawn as "below the floor", never as a zero.
func TestWidgetChartsDrawTheirMarks(t *testing.T) {
	st := string(StackedChart([]string{"W1", "W2"}, []Series{{Name: "opus", Color: "var(--series-1)", Values: []float64{1, 2}}, {Name: "sonnet", Color: "var(--series-2)", Values: []float64{3, 0}}}, StackOpts{Fmt: "money"}))
	if strings.Count(st, `class="stack-bar"`) != 3 || !strings.Contains(st, "W1 · sonnet: $3.00") {
		t.Fatalf("stacked bars: %s", st)
	}
	if a := string(StackedChart([]string{"W1", "W2"}, []Series{{Name: "x", Values: []float64{1, 2}}}, StackOpts{Area: true})); !strings.Contains(a, "stack-area") {
		t.Fatalf("stacked area: %s", a)
	}
	hm := string(Heatmap([]string{"Mon"}, []string{"00", "01"}, [][]float64{{math.NaN(), 4}}, HeatOpts{Fmt: "int"}))
	if !strings.Contains(hm, "below the floor") || !strings.Contains(hm, "Mon 01: 4") {
		t.Fatalf("heatmap: %s", hm)
	}
	fu := string(Funnel([]FunnelStep{{Label: "Installed", Value: 20}, {Label: "Loaded", Value: 8, Note: "40% of installed"}}, "", 0))
	if strings.Count(fu, "funnel-bar") != 2 || !strings.Contains(fu, "40% of installed") {
		t.Fatalf("funnel: %s", fu)
	}
	pr := string(Progress([]ProgressItem{{Label: "release-notes", Value: 21, Total: 40}}, "", 0))
	if !strings.Contains(pr, "21 of 40") {
		t.Fatalf("progress: %s", pr)
	}
	sm := string(SmallMultiples([]Panel{{Title: "a", Value: "1", Values: []float64{1, 2}}}))
	if !strings.Contains(sm, `<div class="multiple"`) || !strings.Contains(sm, "<svg") {
		t.Fatalf("multiples: %s", sm)
	}
	// A panel with a page opens it: the Overview's numbers are the way into the measure pages.
	sm = string(SmallMultiples([]Panel{{Title: "Sessions", Value: "574", Values: []float64{1, 2}, Href: "/measure/sessions?week=2026-W17"}}))
	if !strings.Contains(sm, `<a class="multiple" href="/measure/sessions?week=2026-W17"`) || !strings.HasSuffix(sm, "</a></div>") {
		t.Fatalf("linked multiples: %s", sm)
	}
}
