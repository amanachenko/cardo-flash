package web

import (
	"math"
	"strings"
	"testing"
)

func TestMultiLineChartBreaksAtMissingWeeks(t *testing.T) {
	svg := string(MultiLineChart([]string{"W1", "W2", "W3", "W4"}, []Series{
		{Name: "2.1.90", Color: "var(--series-1)", Values: []float64{0.8, math.NaN(), 0.7, 0.6}},
		{Name: "2.1.101", Color: "var(--series-2)", Values: []float64{math.NaN(), math.NaN(), 0.9, 0.95}},
	}, LineOpts{Label: "cache share", Fmt: "pct"}))
	// 2.1.90 draws W1 alone (no path) then W3–W4; 2.1.101 draws W3–W4: two paths in all.
	if got := strings.Count(svg, `class="stack-edge"`); got != 2 {
		t.Fatalf("paths = %d, want 2:\n%s", got, svg)
	}
	// A dot only where a line could not be drawn (2.1.90's lone W1) and at each line's end.
	if got := strings.Count(svg, `class="dot"`); got != 3 {
		t.Fatalf("dots = %d, want 3", got)
	}
	// Every value stays reachable: the hover layer carries each series' formatted values.
	if !strings.Contains(svg, "data-chart=") || !strings.Contains(svg, "&#34;n&#34;:&#34;2.1.101&#34;") || !strings.Contains(svg, "&#34;90%&#34;") {
		t.Fatalf("the hover layer must carry the week, the series and the value:\n%s", svg)
	}
}

// Ticks under a dollar keep two decimals: a cost-per-prompt axis 5 cents apart must not read
// "$0.1, $0.1, $0.2, $0.2".
func TestSmallTicksStayDistinct(t *testing.T) {
	for v, want := range map[float64]string{0.05: "0.05", 0.1: "0.1", 0.15000000000000002: "0.15", 0.25: "0.25", 2.5: "2.5", 12: "12", 1500: "1.5k"} {
		if got := fmtAxis(v); got != want {
			t.Errorf("fmtAxis(%v) = %q, want %q", v, got, want)
		}
	}
}
