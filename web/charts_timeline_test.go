package web

import (
	"strings"
	"testing"
)

// Labels in one row never run into each other: crowded dots go above and below the line, and the
// earlier label is cut where both rows are taken. A Claude Code version that read less from cache
// is drawn in red.
func TestTimelineLabelsDoNotCollide(t *testing.T) {
	x := func(pos float64) float64 { return 104 + pos*53.3 }
	cases := map[string][]LaneDot{
		// Acme's four recorded changes, a week apart: two rows hold them whole.
		"changes": {{Pos: 6.2, Label: "org CLAUDE.md"}, {Pos: 7.2, Label: "deploy-check"}, {Pos: 8.2, Label: "settings"}, {Pos: 9.2, Label: "acme-standards"}},
		// Long titles crowded into one week: some must be cut.
		"crowded": {{Pos: 1, Label: "Team event: deploy checks"}, {Pos: 1.3, Label: "A second long entry the same week"}, {Pos: 1.6, Label: "A third long entry the same week too"}},
		// A long label near the right edge ends at its dot.
		"right edge": {{Pos: 5.4, Label: "Team event: deploy checks"}, {Pos: 9.1, Label: "Claude Code 2.1.94 reaches Platform and Payments"}},
	}
	for name, dots := range cases {
		ls := layoutLabels(dots, x, 104, 744)
		for row := 0; row < 2; row++ {
			end := -1e9
			for i, l := range ls {
				if l.row != row || l.text == "" {
					continue
				}
				if l.x0 < end {
					t.Errorf("%s: %q starts at %.0f, before the previous label in row %d ends at %.0f", name, l.text, l.x0, row, end)
				}
				if l.x1 > 744+0.5 || l.x0 < 100 {
					t.Errorf("%s: %q runs outside the picture: %.0f to %.0f", name, l.text, l.x0, l.x1)
				}
				if l.text != dots[i].Label && !strings.HasSuffix(l.text, "…") {
					t.Errorf("%s: %q was cut without an ellipsis", name, l.text)
				}
				end = l.x1
			}
		}
		if name == "changes" {
			for i, l := range ls {
				if l.text != dots[i].Label {
					t.Errorf("changes: %q cut to %q; two rows should hold four labels a week apart", dots[i].Label, l.text)
				}
			}
		}
	}

	svg := string(TimelineChart([]string{"W06", "W07"}, []Lane{{Name: "Claude Code", Dots: []LaneDot{{Pos: 0.5, Label: "2.1.89", Tip: "W06 · 2.1.89", Alert: true}, {Pos: 1.5, Label: "2.1.101"}}}}, "test"))
	if !strings.Contains(svg, `class="lane-label lane-alert"`) || !strings.Contains(svg, "fill:var(--bad)") {
		t.Errorf("a version that read less from cache is not drawn in red:\n%s", svg)
	}
	if strings.Count(svg, "lane-alert") != 1 {
		t.Errorf("only the flagged version is red:\n%s", svg)
	}
}
