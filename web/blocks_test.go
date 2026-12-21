package web

// The building blocks every screen draws with (UI.md, "Rules that shape every screen").

import (
	"bytes"
	"strings"
	"testing"
)

type btRow struct {
	Name, Href, Kind   string
	Indent, Muted      bool
	Bar                float64
	Value, Delta, Tone string
	Extra, Volume, Tip string
	More               []string
}

type btTable struct {
	NameHead, ValueHead, ExtraHead, VolumeHead string
	MoreHeads                                  []string
	Rows                                       []btRow
	Empty                                      string
}

func renderPartial(t *testing.T, name string, data any) string {
	t.Helper()
	tpl, err := Page("overview")
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := tpl.ExecuteTemplate(&b, name, data); err != nil {
		t.Fatalf("execute %s: %v", name, err)
	}
	return b.String()
}

// A breakdown row carries one number, its bar and its volume in their own cells; the secondary
// facts are in the hover title, never joined into the row with "·".
func TestBreakdownIsATableWithOneNumberPerCell(t *testing.T) {
	out := renderPartial(t, "breakdown", btTable{NameHead: "Area", ValueHead: "Spend", VolumeHead: "Turns", Rows: []btRow{
		{Name: "Platform", Href: "/spend?area=platform", Bar: 0.62, Value: "$1,240", Volume: "8,400", Tip: "Sonnet 70% · cache 81%"},
		{Name: "Payments", Indent: true, Bar: 1.4, Value: "$410", Volume: "2,100"},
		{Name: "other", Muted: true, Bar: -1, Value: "$90", Volume: "300"},
	}})
	for _, want := range []string{`<th class="r">Spend</th>`, `<th class="r">Turns</th>`, `width:62.0%`, `<b>$1,240</b>`, `<td class="r vol">8,400</td>`,
		`title="Sonnet 70% · cache 81%"`, `data-nav="/spend?area=platform"`, `class="sub"`, `muted`} {
		if !strings.Contains(out, want) {
			t.Errorf("breakdown lacks %q\n%s", want, out)
		}
	}
	if !strings.Contains(out, "width:100.0%") || !strings.Contains(out, "width:0.0%") {
		t.Errorf("a bar outside 0–1 must clamp:\n%s", out)
	}
	if strings.Contains(out, "Cache read") {
		t.Errorf("no ExtraHead draws no extra column:\n%s", out)
	}
	extra := renderPartial(t, "breakdown", btTable{NameHead: "Area", ValueHead: "Spend", ExtraHead: "Cache read", VolumeHead: "Model calls",
		Rows: []btRow{{Name: "Mobile", Bar: 1, Value: "$777", Delta: "-21.9%", Extra: "25%", Volume: "2,688"}}})
	for _, want := range []string{`<th class="r">Cache read</th>`, `<td class="r">25%</td>`, `<td class="r vol">2,688</td>`} {
		if !strings.Contains(extra, want) {
			t.Errorf("breakdown with an extra column lacks %q\n%s", want, extra)
		}
	}
	if empty := renderPartial(t, "breakdown", btTable{ValueHead: "Spend", Empty: "No team at or above the floor this week."}); !strings.Contains(empty, "bt-empty") || strings.Contains(empty, "<table") {
		t.Errorf("an empty breakdown says why, with no table: %s", empty)
	}
}

// The definition lives behind the ⓘ, not in a line under the title.
func TestPanelHeadPutsTheDefinitionBehindTheInfoMark(t *testing.T) {
	head := Funcs["head"].(func(string, string, string, ...string) PanelHead)
	out := renderPartial(t, "panelhead", head("i-users", "By area", "people in the area who used it, of its active people", "/artifacts", "All artifacts"))
	for _, want := range []string{`<use href="#i-users"/>`, `By area`, `data-info="people in the area who used it, of its active people"`, `href="/artifacts"`, `All artifacts →`} {
		if !strings.Contains(out, want) {
			t.Errorf("panel head lacks %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "hint") {
		t.Errorf("panel head still draws a hint line: %s", out)
	}
}

// Every weekly chart draws the organization's changes as event lines with a filled label above
// the plot, and names them in full in the hover layer; several changes in one week share one line
// and one label ("deploy-check +1").
func TestWeeklyChartsDrawEventLines(t *testing.T) {
	labels := []string{"W10", "W11", "W12", "W13"}
	marks := []Mark{{Index: 1, Label: "9 Mar · deploy-check arrived", Short: "deploy-check", Kind: "rollout"}, {Index: 1, Label: "10 Mar · team event", Short: "team event", Kind: "hand entry"}, {Index: 3, Label: "first week anyone used it", Kind: "first"}, {Index: 9, Label: "outside"}}
	charts := map[string]string{
		"line":  string(LineChart([]float64{1, 2, 3, 4}, labels, LineOpts{Fmt: "int", Marks: marks})),
		"multi": string(MultiLineChart(labels, []Series{{Name: "a", Color: "var(--series-1)", Values: []float64{1, 2, 3, 4}}}, LineOpts{Fmt: "int", Marks: marks})),
		"stack": string(StackedChart(labels, []Series{{Name: "a", Color: "var(--series-1)", Values: []float64{1, 2, 3, 4}}}, StackOpts{Fmt: "int", Marks: marks})),
	}
	for name, svg := range charts {
		if n := strings.Count(svg, `class="ev-mark`); n != 2 {
			t.Errorf("%s: %d event lines, want 2 (one per week with changes)", name, n)
		}
		for _, want := range []string{"deploy-check arrived", "team event", "first week anyone used it", "k-first",
			`class="ev-pill"`, ">deploy-check +1</text>", ">first use</text>", `data-x="`, `data-t="`} {
			if !strings.Contains(svg, want) {
				t.Errorf("%s: lacks %q", name, want)
			}
		}
		if strings.Contains(svg, "outside") {
			t.Errorf("%s: a change outside the chart's weeks was drawn", name)
		}
	}
	// Labels that would collide step to a second row; with both rows taken, the line keeps a dot.
	crowded := string(WidgetLine([]float64{1, 2, 3, 4}, labels, LineOpts{Fmt: "int", Marks: []Mark{
		{Index: 0, Short: "a long first label"}, {Index: 1, Short: "a long second label"}, {Index: 2, Short: "a long third label"}}}, 240, 160))
	if strings.Count(crowded, `class="ev-pill"`) != 2 || strings.Count(crowded, `class="ev-dot"`) != 1 {
		t.Errorf("crowded labels: want two pills in two rows and one dot:\n%s", crowded)
	}
	// A one-week chart pads a point in front; its mark moves with the value.
	one := string(LineChart([]float64{5}, []string{"W10"}, LineOpts{Fmt: "int", Marks: []Mark{{Index: 0, Label: "x", Kind: "rollout"}}}))
	if !strings.Contains(one, `&#34;i&#34;:1`) {
		t.Errorf("one-week chart: the mark did not move with the padded value: %s", one)
	}
}

// The Timeline's picture: one lane per source, a rollout's dot opens its page, a change that
// shares its week wears a ring, a long label is cut with the whole title on hover, and a label
// near the right edge ends at its dot.
func TestTimelineChartDrawsLanesAndLinks(t *testing.T) {
	out := string(TimelineChart([]string{"W14", "W15", "W16"}, []Lane{
		{Name: "Claude Code", Dots: []LaneDot{{Pos: 1, Label: "2.1.94", Tip: "W15 · Claude Code 2.1.94"}}},
		{Name: "Rollouts", Dots: []LaneDot{{Pos: 1.1, Label: "acme-standards-v3.md", Tip: "6 Apr · v3", Href: "/artifacts/instructions/acme-standards-v3.md", Warn: true}}},
		{Name: "Hand entries", Dots: []LaneDot{{Pos: 2.9, Label: "Claude Code 2.1.94 reaches Platform and Payments", Tip: "7 Apr · the whole title"}}},
	}, "changes"))
	for _, want := range []string{">Claude Code</text>", ">Rollouts</text>", ">Hand entries</text>", `href="/artifacts/instructions/acme-standards-v3.md"`,
		`class="lane-warn"`, "<title>7 Apr · the whole title</title>", ">Claude Code 2.1.94 reaches Platform and Payments</text>", `text-anchor="end"`, ">W16</text>"} {
		if !strings.Contains(out, want) {
			t.Errorf("timeline chart lacks %q\n%s", want, out)
		}
	}
	if strings.Count(out, `class="lane-warn"`) != 1 {
		t.Errorf("only the change that shares its week wears a ring:\n%s", out)
	}
}

// A table whose rows each carry several measures draws one column per measure, each number in its
// own cell, in the order the headings name them.
func TestBreakdownDrawsOneColumnPerFurtherMeasure(t *testing.T) {
	out := renderPartial(t, "breakdown", btTable{NameHead: "Repository", ValueHead: "Commits", MoreHeads: []string{"Merged", "Median merge"},
		Rows: []btRow{{Name: "example/api", Bar: 1, Value: "64", More: []string{"7", "18.7 h"}}}})
	for _, want := range []string{`<th class="r">Merged</th><th class="r">Median merge</th>`, `<td class="r">7</td><td class="r">18.7 h</td>`} {
		if !strings.Contains(out, want) {
			t.Errorf("breakdown with further columns lacks %q\n%s", want, out)
		}
	}
}

// A chart whose sentence states the median labels its median line with that same text.
func TestMultiLineMedianLabelSaysWhatTheSentenceSays(t *testing.T) {
	med := 7490.0
	svg := string(MultiLineChart([]string{"W1", "W2"}, []Series{{Name: "start", Values: []float64{7000, 7980}}},
		LineOpts{Fmt: "axis", Ref: &med, RefText: "7.5k"}))
	if !strings.Contains(svg, ">median 7.5k<") {
		t.Errorf("median label not the given text: %s", svg)
	}
	if svg := string(MultiLineChart([]string{"W1", "W2"}, []Series{{Name: "start", Values: []float64{7000, 7980}}},
		LineOpts{Fmt: "axis", Ref: &med})); !strings.Contains(svg, ">median 7.5k<") {
		t.Errorf("without RefText the median is formatted by Fmt: %s", svg)
	}
}
