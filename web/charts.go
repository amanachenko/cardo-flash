package web

// The chart drawing (spark, lineChart, beforeAfter, hBarChart) runs on the server: it writes SVG
// strings, so the first paint carries the charts and no build step exists. Numbers are formatted by a named formatter ("int", "money", "one", "axis") because
// template actions cannot carry Go functions as arguments.

import (
	"fmt"
	"html"
	"html/template"
	"math"
	"strings"
)

// SVG is the finished markup a template writes verbatim.
type SVG = template.HTML

// LineOpts are lineChart's options.
type LineOpts struct {
	Label string // aria-label
	Color string // CSS color, e.g. "var(--series-3)"
	Unit  string // axis unit caption, drawn when short
	Fmt   string // value formatter name
	Ref   *float64
	// RefText, when set, is the median line's label in place of Ref formatted by Fmt, so a chart
	// says the same number as the sentence above it.
	RefText string
	Marks   []Mark // changes drawn as event lines (charts_marks.go)
	// H is the drawing's height in viewBox units; 0 is the default 280. A chart that shares its
	// page with others draws lower so the page stays short.
	H float64
}

// BarItem is one row of a breakdown bar chart.
type BarItem struct {
	Label string
	Value float64
}

// BarOpts are hBarChart's options.
type BarOpts struct {
	Label  string
	Fmt    string
	Color  string   // single color when Colors is empty
	Colors []string // cyclic series colors
}

// BAData is one before/after comparison: one dot per person, and the pooled medians the dots
// are read against.
type BAData struct {
	Before, After []float64
	MedianBefore  float64
	MedianAfter   float64
	Prefix        string // "$" for money, "" otherwise
	Label         string
	Left, Right   string  // the two columns' names; empty is "before" and "after"
	H             float64 // drawing height; 0 is 280
	// RefWord names the two reference lines: "median" (empty) for the middle person, "overall"
	// for a rate pooled over everyone. Fmt is how values read: "one" (empty) one decimal,
	// "money" dollars and cents, "axis" a short count (45k).
	RefWord, Fmt string
}

// spark is the 12-week sparkline in a measure card.
func Spark(values []float64, w, h int, color string) SVG {
	if len(values) == 0 {
		values = []float64{0, 0}
	}
	min, max := minMax(values)
	span := max - min
	if span == 0 {
		span = 1
	}
	p := 3.0
	n := len(values)
	x := func(i int) float64 { return p + float64(i)*(float64(w)-2*p)/float64(n-1) }
	y := func(v float64) float64 { return float64(h) - p - (v-min)/span*(float64(h)-2*p) }
	pts := make([][2]float64, n)
	for i, v := range values {
		pts[i] = [2]float64{x(i), y(v)}
	}
	line := pathOf(pts)
	area := line + fmt.Sprintf(" L%.1f %.0f L%.1f %.0f Z", pts[n-1][0], float64(h)-p, pts[0][0], float64(h)-p)
	last := pts[n-1]
	return SVG(fmt.Sprintf(
		`<svg class="spark" viewBox="0 0 %d %d" aria-hidden="true"><path d="%s" fill="%s" opacity=".10"></path><path d="%s" fill="none" stroke="%s" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" vector-effect="non-scaling-stroke"></path><circle cx="%.1f" cy="%.1f" r="2.4" fill="var(--ink)"></circle></svg>`,
		w, h, area, color, line, color, last[0], last[1]))
}

// LineChart is the trend chart in a panel.
func LineChart(values []float64, labels []string, opts LineOpts) SVG {
	return lineChartAt(values, labels, opts, 760, orF(opts.H, 280))
}

func lineChartAt(values []float64, labels []string, opts LineOpts, w, h float64) SVG {
	if len(values) == 0 {
		values = []float64{0}
	}
	for len(labels) < len(values) {
		labels = append(labels, "")
	}
	pl, pr, pt, pb := 54.0, 24.0, 28.0, 38.0
	pt += markRoom(opts.Marks)
	color := opts.Color
	if color == "" {
		color = "var(--chart-1)"
	}
	maxV := niceMax(maxOf(values) * 1.02)
	if opts.Fmt == "int" {
		// Counts get whole-number gridlines: 0, 1, 2, 3, 4 — never 0, 1, 1, 2, 3 from rounding.
		step := math.Ceil(maxOf(values) / 4)
		if step < 1 {
			step = 1
		}
		maxV = step * 4
	}
	if maxV <= 0 {
		maxV = 1
	}
	shift := len(values) == 1
	if shift {
		values = append([]float64{values[0]}, values...)
		labels = append([]string{""}, labels...)
	}
	x := func(i int) float64 { return pl + float64(i)*(w-pl-pr)/float64(len(values)-1) }
	y := func(v float64) float64 { return pt + (maxV-v)/maxV*(h-pt-pb) }
	pts := make([][2]float64, len(values))
	for i, v := range values {
		pts[i] = [2]float64{x(i), y(v)}
	}
	line := pathOf(pts)
	area := line + fmt.Sprintf(" L%.1f %.0f L%.1f %.0f Z", x(len(values)-1), h-pb, x(0), h-pb)

	var b strings.Builder
	nt := tickCount(maxV)
	for k := 0; k <= nt; k++ {
		v := maxV * float64(k) / float64(nt)
		gy := y(v)
		fmt.Fprintf(&b, `<line class="grid" x1="%.0f" y1="%.1f" x2="%.0f" y2="%.1f"/>`, pl, gy, w-pr, gy)
		fmt.Fprintf(&b, `<text x="%.0f" y="%.1f" text-anchor="end">%s</text>`, pl-10, gy+3, html.EscapeString(fmtByKind(tickKind(opts.Fmt), v)))
	}
	every := 1
	if w < 760 {
		every = labelEvery(len(values), w-pl-pr)
	}
	for i, l := range labels[:len(values)] {
		if i%every != 0 && i != len(values)-1 {
			continue
		}
		fmt.Fprintf(&b, `<text x="%.1f" y="%.0f" text-anchor="middle">%s</text>`, x(i), h-12, html.EscapeString(l))
	}
	hs := hoverSeries{Name: opts.Unit, Color: color}
	xs := make([]float64, len(pts))
	for i, p := range pts {
		xs[i] = p[0]
		hs.Values = append(hs.Values, fmtByKind(opts.Fmt, values[i]))
		hs.Y = append(hs.Y, yp(p[1]))
	}
	if opts.Ref != nil {
		fmt.Fprintf(&b, `<line class="ref" x1="%.0f" y1="%.1f" x2="%.0f" y2="%.1f"/><text class="ref-label" x="%.0f" y="%.1f" text-anchor="start">median %s</text>`,
			pl, y(*opts.Ref), w-pr, y(*opts.Ref), pl+6, y(*opts.Ref)-6, html.EscapeString(fmtByKind(opts.Fmt, *opts.Ref)))
	}
	marks := opts.Marks
	if shift {
		// A one-value chart is drawn as two points; its marks move with the value.
		marks = shiftMarks(marks)
	}
	hm := drawMarks(&b, marks, len(values), x, pt, h-pb, pl, w-pr)
	if opts.Unit != "" && len(opts.Unit) <= 8 {
		fmt.Fprintf(&b, `<text class="unit-label" x="%.0f" y="%.0f" text-anchor="end">%s</text>`, pl-10, pt-10, html.EscapeString(opts.Unit))
	}
	last := pts[len(pts)-1]
	fmt.Fprintf(&b, `<text class="last-label" x="%.1f" y="%.1f" text-anchor="end">%s</text>`,
		last[0]-8, last[1]-10, html.EscapeString(fmtByKind(opts.Fmt, values[len(values)-1])))
	end := fmt.Sprintf(`<circle class="dot" cx="%.1f" cy="%.1f" r="4"/>`, last[0], last[1])
	hover := hoverAttr(hoverData{X: xs, Labels: labels[:len(values)], Series: []hoverSeries{hs}, Marks: hm, Top: pt, Bottom: h - pb})
	return SVG(fmt.Sprintf(`<svg class="chart" style="--series:%s" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s"%s>%s<path class="area" d="%s"/><path class="line" d="%s"/>%s</svg>`,
		color, w, h, html.EscapeString(opts.Label), hover, b.String(), area, line, end))
}

// BeforeAfterChart draws the per-person dots and the pooled medians.
func BeforeAfterChart(d BAData) SVG {
	w, h := 760.0, orF(d.H, 280)
	pl, pr, pt, pb := 54.0, 24.0, 28.0, 44.0
	left, right := orDefault(d.Left, "before"), orDefault(d.Right, "after")
	all := append(append([]float64{}, d.Before...), d.After...)
	if len(all) == 0 {
		all = []float64{0}
	}
	maxV := niceMax(maxOf(all) * 1.05)
	if maxV <= 0 {
		maxV = 1
	}
	y := func(v float64) float64 { return pt + (maxV-v)/maxV*(h-pt-pb) }
	xb := pl + 110
	xa := w - pr - 110
	jitter := func(i int) float64 { return float64((i%3)-1) * 9 }

	var b strings.Builder
	nt := tickCount(maxV)
	for k := 0; k <= nt; k++ {
		v := maxV * float64(k) / float64(nt)
		gy := y(v)
		fmt.Fprintf(&b, `<line class="grid" x1="%.0f" y1="%.1f" x2="%.0f" y2="%.1f"/>`, pl, gy, w-pr, gy)
		fmt.Fprintf(&b, `<text x="%.0f" y="%.1f" text-anchor="end">%s%s</text>`, pl-10, gy+3, d.Prefix, html.EscapeString(fmtByKind("axis", v)))
	}
	n := len(d.Before)
	if len(d.After) < n {
		n = len(d.After)
	}
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `<line class="ba-line" x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"/>`,
			xb+jitter(i), y(d.Before[i]), xa+jitter(i), y(d.After[i]))
	}
	val := func(v float64) string {
		switch d.Fmt {
		case "money":
			return Money(v)
		case "axis":
			return d.Prefix + fmtAxis(v)
		}
		return d.Prefix + OneDec(v)
	}
	ref := orDefault(d.RefWord, "median")
	for i, v := range d.Before {
		fmt.Fprintf(&b, `<circle class="before-dot" cx="%.1f" cy="%.1f" r="3"><title>%s: %s</title></circle>`, xb+jitter(i), y(v), html.EscapeString(left), html.EscapeString(val(v)))
	}
	for i, v := range d.After {
		fmt.Fprintf(&b, `<circle class="after-dot" cx="%.1f" cy="%.1f" r="3"><title>%s: %s</title></circle>`, xa+jitter(i), y(v), html.EscapeString(right), html.EscapeString(val(v)))
	}
	fmt.Fprintf(&b, `<line class="median" x1="%.0f" y1="%.1f" x2="%.0f" y2="%.1f"/><text class="median-label" x="%.0f" y="%.1f" text-anchor="end">%s %s</text>`,
		xb-40, y(d.MedianBefore), xb+40, y(d.MedianBefore), xb-46, y(d.MedianBefore)-6, ref, html.EscapeString(val(d.MedianBefore)))
	fmt.Fprintf(&b, `<line class="median" x1="%.0f" y1="%.1f" x2="%.0f" y2="%.1f"/><text class="median-label" x="%.0f" y="%.1f">%s %s</text>`,
		xa-40, y(d.MedianAfter), xa+40, y(d.MedianAfter), xa+46, y(d.MedianAfter)-6, ref, html.EscapeString(val(d.MedianAfter)))
	fmt.Fprintf(&b, `<line class="base" x1="%.0f" y1="%.0f" x2="%.0f" y2="%.0f"/><text x="%.0f" y="%.0f" text-anchor="middle">%s</text><text x="%.0f" y="%.0f" text-anchor="middle">%s</text>`,
		pl, h-pb, w-pr, h-pb, xb, h-12, html.EscapeString(left), xa, h-12, html.EscapeString(right))
	return SVG(fmt.Sprintf(`<svg class="chart" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">%s</svg>`,
		w, h, html.EscapeString(orDefault(d.Label, "before and after, failed calls per 100")), b.String()))
}

// HBarChart is the breakdown bar chart beside a measure.
func HBarChart(items []BarItem, opts BarOpts) SVG {
	return hBarChartAt(items, opts, 760)
}

func hBarChartAt(items []BarItem, opts BarOpts, w float64) SVG {
	labelW, valueW, rowH := math.Min(190, w*0.36), 86.0, 34.0
	if w < 760 {
		valueW = 70
	}
	top, bottom := 6.0, 6.0
	h := top + float64(len(items))*rowH + bottom
	if h < 120 {
		h = 120
	}
	maxV := 1.0
	for _, it := range items {
		if it.Value > maxV {
			maxV = it.Value
		}
	}
	var b strings.Builder
	for i, it := range items {
		y := top + float64(i)*rowH
		bh := 16.0
		by := y + 7
		bw := (w - labelW - valueW - 14) * it.Value / maxV
		if bw < 2 {
			bw = 2
		}
		col := opts.Color
		if col == "" {
			col = "var(--chart-1)"
		}
		if len(opts.Colors) > 0 {
			col = opts.Colors[i%len(opts.Colors)]
		}
		// Long names are cut to the label column; the full name stays in a tooltip.
		label := it.Label
		if r := []rune(label); len(r) > 24 {
			label = string(r[:23]) + "…"
		}
		fmt.Fprintf(&b, `<g><title>%s</title><text class="bar-label" x="%.0f" y="%.0f" text-anchor="end">%s</text>`, html.EscapeString(it.Label), labelW-10, by+12, html.EscapeString(label))
		fmt.Fprintf(&b, `<rect class="bar-track" x="%.0f" y="%.0f" width="%.0f" height="%.0f" rx="3"/>`, labelW, by, w-labelW-valueW-14, bh)
		fmt.Fprintf(&b, `<rect class="bar-mark" style="--bar-color:%s" x="%.0f" y="%.0f" width="%.1f" height="%.0f" rx="3"/>`, col, labelW, by, bw, bh)
		fmt.Fprintf(&b, `<text class="bar-value" x="%.0f" y="%.0f">%s</text></g>`, w-valueW, by+12, html.EscapeString(fmtByKind(opts.Fmt, it.Value)))
	}
	return SVG(fmt.Sprintf(`<svg class="chart" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">%s</svg>`,
		w, h, html.EscapeString(orDefault(opts.Label, "breakdown")), b.String()))
}

// SERIES is the order series take in a chart with several: blue, orange, teal, violet, cyan,
// rose, indigo, amber. Neighbors in this order stay apart for colorblind readers in both themes
// (checked with the dataviz palette validator); the token numbers stay the measures' own colors.
var SERIES = []string{
	"var(--series-1)", "var(--series-4)", "var(--series-2)", "var(--series-3)",
	"var(--series-5)", "var(--series-6)", "var(--series-8)", "var(--series-7)",
}

var SERIES_SOFT = []string{
	"var(--series-1-soft)", "var(--series-4-soft)", "var(--series-2-soft)", "var(--series-3-soft)",
	"var(--series-5-soft)", "var(--series-6-soft)", "var(--series-8-soft)", "var(--series-7-soft)",
}

// Formatters, by name. "axis" is the compact tick label; the others are value labels.
func fmtByKind(kind string, v float64) string {
	switch kind {
	case "int":
		return Comma(int64(math.Round(v)))
	case "money":
		return Money(v)
	case "one":
		return OneDec(v)
	case "pct":
		return Pct(v)
	case "moneyaxis":
		return "$" + fmtAxis(v)
	default: // "axis"
		return fmtAxis(v)
	}
}

// tickKind is the formatter for an axis tick: clean round numbers ($3.8k, 75), never the value
// formatter's cents or decimals ($3750.00, 75.0). Shares and counts read the same either way.
func tickKind(kind string) string {
	switch kind {
	case "money", "moneyaxis":
		return "moneyaxis"
	case "pct", "int":
		return kind
	}
	return "axis"
}

// Money renders "$412.80".
func Money(v float64) string { return fmt.Sprintf("$%.2f", v) }

// Comma renders "2,431".
func Comma(n int64) string {
	neg := n < 0
	s := fmt.Sprintf("%.0f", math.Abs(float64(n)))
	out := ""
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out += ","
		}
		out += string(c)
	}
	if neg {
		return "-" + out
	}
	return out
}

// OneDec renders "4.8".
func OneDec(v float64) string {
	return fmt.Sprintf("%.1f", v)
}

// Pct renders "94%" (a rounded share).
func Pct(share float64) string {
	return fmt.Sprintf("%d%%", int(math.Round(share*100)))
}

func fmtAxis(v float64) string {
	a := math.Abs(v)
	switch {
	case a >= 1000:
		k := v / 1000
		if math.Mod(v, 1000) != 0 {
			return fmt.Sprintf("%.1fk", k)
		}
		return fmt.Sprintf("%.0fk", k)
	case a >= 10:
		return fmt.Sprintf("%.0f", v)
	case a >= 1:
		return fmt.Sprintf("%v", math.Round(v*10)/10)
	default: // steps under 1 ($0.05 apart): two decimals, so no two ticks read the same
		return fmt.Sprintf("%v", math.Round(v*100)/100)
	}
}

// niceMax is the top of an axis that reaches v in four or five round steps (1, 2, 2.5 or 5 times a
// power of ten), the lower of the two: every tick is a clean number (0, 1k, 2k … 5k, never 3,750)
// and the plot keeps its height.
func niceMax(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 1
	}
	best := 0.0
	for _, n := range []float64{4, 5} {
		if m := n * niceStep(v/n); best == 0 || m < best {
			best = m
		}
	}
	return best
}

// tickCount is how many intervals split [0, maxV] into round steps: 4 or 5 (4 when neither is).
func tickCount(maxV float64) int {
	for _, n := range []int{4, 5} {
		st := maxV / float64(n)
		if st <= 0 {
			continue
		}
		m := st / math.Pow(10, math.Floor(math.Log10(st)))
		for _, r := range []float64{1, 2, 2.5, 5, 10} {
			if math.Abs(m-r) < 1e-6 {
				return n
			}
		}
	}
	return 4
}

func niceStep(v float64) float64 {
	p := math.Pow(10, math.Floor(math.Log10(v)))
	n := v / p
	s := 10.0
	switch {
	case n <= 1:
		s = 1
	case n <= 2:
		s = 2
	case n <= 2.5:
		s = 2.5
	case n <= 5:
		s = 5
	}
	return s * p
}

func minMax(vals []float64) (float64, float64) {
	min, max := vals[0], vals[0]
	for _, v := range vals {
		if v < min {
			min = v
		}
		if v > max {
			max = v
		}
	}
	return min, max
}

func maxOf(vals []float64) float64 {
	_, max := minMax(vals)
	return max
}

func pathOf(pts [][2]float64) string {
	var b strings.Builder
	for i, p := range pts {
		if i == 0 {
			b.WriteString("M")
		} else {
			b.WriteString(" L")
		}
		fmt.Fprintf(&b, "%.1f %.1f", p[0], p[1])
	}
	return b.String()
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// MultiLineChart draws several series over the same labels (weeks), one line each (cache
// share by Claude Code version). A NaN value is a week the series has no row: the line breaks
// there instead of dropping to zero. Colors are the series' own; the legend is the page's.
func MultiLineChart(labels []string, series []Series, opts LineOpts) SVG {
	w, h := 760.0, orF(opts.H, 280)
	pl, pr, pt, pb := 54.0, 24.0, 28.0, 38.0
	pt += markRoom(opts.Marks)
	n := len(labels)
	if n < 2 || len(series) == 0 {
		return ""
	}
	var all []float64
	for _, s := range series {
		for _, v := range s.Values {
			if !math.IsNaN(v) {
				all = append(all, v)
			}
		}
	}
	if opts.Ref != nil && !math.IsNaN(*opts.Ref) {
		all = append(all, *opts.Ref)
	}
	maxV := niceMax(maxOf(all) * 1.02)
	if opts.Fmt == "pct" && maxV > 1 {
		maxV = 1
	}
	x := func(i int) float64 { return pl + float64(i)*(w-pl-pr)/float64(n-1) }
	y := func(v float64) float64 { return pt + (maxV-v)/maxV*(h-pt-pb) }

	var b strings.Builder
	nt := tickCount(maxV)
	for k := 0; k <= nt; k++ {
		v := maxV * float64(k) / float64(nt)
		fmt.Fprintf(&b, `<line class="grid" x1="%.0f" y1="%.1f" x2="%.0f" y2="%.1f"/>`, pl, y(v), w-pr, y(v))
		fmt.Fprintf(&b, `<text x="%.0f" y="%.1f" text-anchor="end">%s</text>`, pl-10, y(v)+3, html.EscapeString(fmtByKind(opts.Fmt, v)))
	}
	for i, l := range labels {
		fmt.Fprintf(&b, `<text x="%.1f" y="%.0f" text-anchor="middle">%s</text>`, x(i), h-12, html.EscapeString(l))
	}
	if opts.Ref != nil && !math.IsNaN(*opts.Ref) {
		ry := y(*opts.Ref)
		text := opts.RefText
		if text == "" {
			text = fmtByKind(opts.Fmt, *opts.Ref)
		}
		fmt.Fprintf(&b, `<line class="ref" x1="%.0f" y1="%.1f" x2="%.0f" y2="%.1f"/><text class="ref-label" x="%.0f" y="%.1f" text-anchor="start">median %s</text>`,
			pl, ry, w-pr, ry, pl+6, ry-6, html.EscapeString(text))
	}
	// Lines first, then each series' end dot on top, so no line crosses a dot. A point alone (a
	// week with no neighbor) keeps a dot, or it would not be drawn at all. Every value is in the
	// hover layer.
	var dots strings.Builder
	hd := hoverData{Labels: labels, Top: pt, Bottom: h - pb}
	for i := 0; i < n; i++ {
		hd.X = append(hd.X, x(i))
	}
	hd.Marks = drawMarks(&b, opts.Marks, n, x, pt, h-pb, pl, w-pr)
	for _, s := range series {
		hs := hoverSeries{Name: s.Name, Color: s.Color}
		var seg [][2]float64
		flush := func() {
			switch {
			case len(seg) > 1:
				fmt.Fprintf(&b, `<path class="stack-edge" style="--s:%s" d="%s"/>`, s.Color, pathOf(seg))
			case len(seg) == 1:
				fmt.Fprintf(&dots, `<circle class="dot" style="--series:%s" cx="%.1f" cy="%.1f" r="3"/>`, s.Color, seg[0][0], seg[0][1])
			}
			seg = seg[:0]
		}
		lastI := -1
		for i := 0; i < n; i++ {
			v := math.NaN()
			if i < len(s.Values) {
				v = s.Values[i]
			}
			if math.IsNaN(v) {
				hs.Values = append(hs.Values, "")
				hs.Y = append(hs.Y, nil)
				flush()
				continue
			}
			seg = append(seg, [2]float64{x(i), y(v)})
			hs.Values = append(hs.Values, fmtByKind(opts.Fmt, v))
			hs.Y = append(hs.Y, yp(y(v)))
			lastI = i
		}
		if len(seg) > 1 && lastI == n-1 {
			fmt.Fprintf(&dots, `<circle class="dot" style="--series:%s" cx="%.1f" cy="%.1f" r="4"/>`, s.Color, seg[len(seg)-1][0], seg[len(seg)-1][1])
		}
		flush()
		hd.Series = append(hd.Series, hs)
	}
	b.WriteString(dots.String())
	if opts.Unit != "" && len(opts.Unit) <= 8 {
		fmt.Fprintf(&b, `<text class="unit-label" x="%.0f" y="%.0f" text-anchor="end">%s</text>`, pl-10, pt-10, html.EscapeString(opts.Unit))
	}
	return SVG(fmt.Sprintf(`<svg class="chart" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s"%s>%s</svg>`,
		w, h, html.EscapeString(opts.Label), hoverAttr(hd), b.String()))
}
