package web

// The Overview widget charts: stacked bars and stacked area over weeks, a weekday × hour
// heatmap, a funnel, progress bars (N of M) and small multiples. Same rules as charts.go: plain
// SVG strings drawn on the server, class names styled by app.css, every
// mark carries a <title> with its value, colors are the categorical series tokens. Each chart
// takes its own viewBox width so a one-third widget draws at its own scale instead of shrinking
// a full-width drawing until the labels are unreadable.

import (
	"fmt"
	"html"
	"math"
	"strings"
)

// Series is one stacked layer: a name, a color and one value per label.
type Series struct {
	Name   string
	Color  string
	Values []float64
}

// StackOpts configures StackedChart. Area draws a stacked area instead of bars.
type StackOpts struct {
	Label string
	Fmt   string
	W, H  float64
	Area  bool
	Marks []Mark // changes drawn as event lines (charts_marks.go)
}

// StackedChart draws series stacked per label (weeks), as bars or as areas.
func StackedChart(labels []string, series []Series, opts StackOpts) SVG {
	w, h := orF(opts.W, 560), orF(opts.H, 240)
	pl, pr, pt, pb := 46.0, 12.0, 16.0, 30.0
	pt += markRoom(opts.Marks)
	n := len(labels)
	if n == 0 {
		return SVG(fmt.Sprintf(`<svg class="chart" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s"></svg>`, w, h, html.EscapeString(opts.Label)))
	}
	totals := make([]float64, n)
	for _, s := range series {
		for i := 0; i < n && i < len(s.Values); i++ {
			totals[i] += s.Values[i]
		}
	}
	maxV := niceMax(maxOf(totals) * 1.02)
	y := func(v float64) float64 { return pt + (maxV-v)/maxV*(h-pt-pb) }
	step := (w - pl - pr) / float64(n)
	xc := func(i int) float64 { return pl + step*(float64(i)+0.5) }

	var b strings.Builder
	nt := tickCount(maxV)
	for k := 0; k <= nt; k++ {
		v := maxV * float64(k) / float64(nt)
		fmt.Fprintf(&b, `<line class="grid" x1="%.0f" y1="%.1f" x2="%.0f" y2="%.1f"/>`, pl, y(v), w-pr, y(v))
		fmt.Fprintf(&b, `<text x="%.0f" y="%.1f" text-anchor="end">%s</text>`, pl-8, y(v)+3, html.EscapeString(fmtByKind(axisKind(opts.Fmt), v)))
	}
	every := labelEvery(n, w)
	for i, l := range labels {
		if i%every == 0 || i == n-1 {
			fmt.Fprintf(&b, `<text x="%.1f" y="%.0f" text-anchor="middle">%s</text>`, xc(i), h-10, html.EscapeString(l))
		}
	}
	base := make([]float64, n)
	if opts.Area {
		for _, s := range series {
			top := make([][2]float64, n)
			bot := make([][2]float64, n)
			for i := 0; i < n; i++ {
				v := at(s.Values, i)
				bot[i] = [2]float64{xc(i), y(base[i])}
				base[i] += v
				top[i] = [2]float64{xc(i), y(base[i])}
			}
			d := pathOf(top)
			for i := n - 1; i >= 0; i-- {
				d += fmt.Sprintf(" L%.1f %.1f", bot[i][0], bot[i][1])
			}
			fmt.Fprintf(&b, `<path class="stack-area" style="--s:%s" d="%s Z"><title>%s</title></path>`, s.Color, d, html.EscapeString(s.Name))
			fmt.Fprintf(&b, `<path class="stack-edge" style="--s:%s" d="%s"/>`, s.Color, pathOf(top))
		}
	} else {
		bw := math.Max(step*0.62, 2)
		for _, s := range series {
			for i := 0; i < n; i++ {
				v := at(s.Values, i)
				if v <= 0 {
					continue
				}
				y0, y1 := y(base[i]), y(base[i]+v)
				base[i] += v
				fmt.Fprintf(&b, `<rect class="stack-bar" style="--s:%s" x="%.1f" y="%.1f" width="%.1f" height="%.1f"><title>%s · %s: %s</title></rect>`,
					s.Color, xc(i)-bw/2, y1, bw, math.Max(y0-y1, 0.5), html.EscapeString(labels[i]), html.EscapeString(s.Name), html.EscapeString(fmtByKind(opts.Fmt, v)))
			}
		}
	}
	fmt.Fprintf(&b, `<line class="base" x1="%.0f" y1="%.1f" x2="%.0f" y2="%.1f"/>`, pl, h-pb, w-pr, h-pb)
	// The hover layer lists every layer at a week, topmost first, as the stack reads.
	hd := hoverData{Labels: labels, Top: pt, Bottom: h - pb}
	for i := 0; i < n; i++ {
		hd.X = append(hd.X, xc(i))
	}
	hd.Marks = drawMarks(&b, opts.Marks, n, xc, pt, h-pb, pl, w-pr)
	for k := len(series) - 1; k >= 0; k-- {
		s := series[k]
		hs := hoverSeries{Name: s.Name, Color: s.Color}
		for i := 0; i < n; i++ {
			hs.Values = append(hs.Values, fmtByKind(opts.Fmt, at(s.Values, i)))
		}
		hd.Series = append(hd.Series, hs)
	}
	return SVG(fmt.Sprintf(`<svg class="chart" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s"%s>%s</svg>`,
		w, h, html.EscapeString(opts.Label), hoverAttr(hd), b.String()))
}

// HeatOpts configures Heatmap. A NaN value is a cell below the floor: drawn as an empty, hatched
// cell with "below the floor" in its title, never as zero.
type HeatOpts struct {
	Label string
	Fmt   string
	W     float64
	Color string
}

// Heatmap draws rows × columns of cells whose opacity follows the value (weekday × hour).
func Heatmap(rows, cols []string, values [][]float64, opts HeatOpts) SVG {
	w := orF(opts.W, 560)
	pl, pt, pb := 34.0, 4.0, 22.0
	nc := len(cols)
	if nc == 0 || len(rows) == 0 {
		return SVG(fmt.Sprintf(`<svg class="chart" viewBox="0 0 %.0f 60" role="img" aria-label="%s"></svg>`, w, html.EscapeString(opts.Label)))
	}
	cw := (w - pl - 4) / float64(nc)
	ch := math.Min(math.Max(cw*0.9, 10), 22)
	h := pt + ch*float64(len(rows)) + pb
	maxV := 0.0
	for _, r := range values {
		for _, v := range r {
			if !math.IsNaN(v) && v > maxV {
				maxV = v
			}
		}
	}
	if maxV <= 0 {
		maxV = 1
	}
	color := opts.Color
	if color == "" {
		color = "var(--series-1)"
	}
	var b strings.Builder
	for ri, rl := range rows {
		yy := pt + ch*float64(ri)
		fmt.Fprintf(&b, `<text x="%.0f" y="%.1f" text-anchor="end">%s</text>`, pl-6, yy+ch/2+3.5, html.EscapeString(rl))
		for ci := 0; ci < nc; ci++ {
			v := 0.0
			if ri < len(values) && ci < len(values[ri]) {
				v = values[ri][ci]
			}
			x := pl + cw*float64(ci)
			if math.IsNaN(v) {
				fmt.Fprintf(&b, `<rect class="heat-cell floor" x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="2"><title>%s %s: below the floor</title></rect>`,
					x+1, yy+1, cw-2, ch-2, html.EscapeString(rl), html.EscapeString(cols[ci]))
				continue
			}
			op := 0.06 // an hour with no turns still draws its cell, faintly
			if v > 0 {
				op = 0.12 + 0.88*v/maxV
			}
			fmt.Fprintf(&b, `<rect class="heat-cell" style="--s:%s;--o:%.2f" x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="2"><title>%s %s: %s</title></rect>`,
				color, op, x+1, yy+1, cw-2, ch-2, html.EscapeString(rl), html.EscapeString(cols[ci]), html.EscapeString(fmtByKind(opts.Fmt, v)))
		}
	}
	every := labelEvery(nc, w)
	for ci, c := range cols {
		if ci%every == 0 {
			fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="middle">%s</text>`, pl+cw*(float64(ci)+0.5), h-6, html.EscapeString(c))
		}
	}
	return SVG(fmt.Sprintf(`<svg class="chart" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">%s</svg>`,
		w, h, html.EscapeString(opts.Label), b.String()))
}

// FunnelStep is one funnel stage: its people and the note beside them (the volume it is a share
// of).
type FunnelStep struct {
	Label string
	Value float64
	Note  string
}

// Funnel draws stages as centered bars narrowing with the value, the value and note beside each.
// The stages are one population narrowing, so they share one color: width carries the story.
func Funnel(steps []FunnelStep, label string, w float64) SVG {
	w = orF(w, 560)
	labelW, valueW, rowH := 132.0, 150.0, 34.0
	h := float64(len(steps))*rowH + 6
	maxV := 1.0
	for _, s := range steps {
		maxV = math.Max(maxV, s.Value)
	}
	track := w - labelW - valueW
	var b strings.Builder
	for i, s := range steps {
		y := 3 + float64(i)*rowH
		bw := math.Max(track*s.Value/maxV, 2)
		x := labelW + (track-bw)/2
		fmt.Fprintf(&b, `<text class="bar-label" x="%.0f" y="%.1f" text-anchor="end">%s</text>`, labelW-10, y+18, html.EscapeString(s.Label))
		fmt.Fprintf(&b, `<rect class="funnel-bar" style="--s:%s" x="%.1f" y="%.1f" width="%.1f" height="24" rx="4"><title>%s: %s</title></rect>`,
			seriesAt(0), x, y, bw, html.EscapeString(s.Label), html.EscapeString(fmtByKind("int", s.Value)))
		fmt.Fprintf(&b, `<text class="bar-value" x="%.0f" y="%.1f">%s</text>`, labelW+track+10, y+12, html.EscapeString(fmtByKind("int", s.Value)))
		if s.Note != "" {
			fmt.Fprintf(&b, `<text class="bar-note" x="%.0f" y="%.1f">%s</text>`, labelW+track+10, y+25, html.EscapeString(s.Note))
		}
	}
	return SVG(fmt.Sprintf(`<svg class="chart" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">%s</svg>`,
		w, h, html.EscapeString(orDefault(label, "funnel")), b.String()))
}

// ProgressItem is one N-of-M bar.
type ProgressItem struct {
	Label     string
	Value     float64
	Total     float64
	Note      string
	ValueText string // replaces "N of M" and leaves the track unfilled
}

// Progress draws one track per item, filled to Value of Total, with "N of M" beside it. Every
// item is the same measure (a share of its total), so every fill takes one color.
func Progress(items []ProgressItem, label string, w float64) SVG {
	w = orF(w, 560)
	labelW, valueW, rowH := 132.0, 110.0, 38.0
	h := float64(len(items))*rowH + 4
	track := w - labelW - valueW
	var b strings.Builder
	for i, it := range items {
		y := 4 + float64(i)*rowH
		share := 0.0
		if it.Total > 0 {
			share = math.Min(it.Value/it.Total, 1)
		}
		fmt.Fprintf(&b, `<text class="bar-label" x="%.0f" y="%.1f" text-anchor="end">%s</text>`, labelW-10, y+12, html.EscapeString(it.Label))
		fmt.Fprintf(&b, `<rect class="bar-track" x="%.0f" y="%.1f" width="%.1f" height="12" rx="6"/>`, labelW, y+2, track)
		if it.ValueText != "" {
			fmt.Fprintf(&b, `<text class="bar-value" x="%.0f" y="%.1f">%s</text>`, labelW+track+10, y+12, html.EscapeString(it.ValueText))
		} else {
			fmt.Fprintf(&b, `<rect class="progress-mark" style="--s:%s" x="%.0f" y="%.1f" width="%.1f" height="12" rx="6"><title>%s: %s of %s</title></rect>`,
				seriesAt(0), labelW, y+2, math.Max(track*share, 3), html.EscapeString(it.Label), Comma(int64(it.Value)), Comma(int64(it.Total)))
			fmt.Fprintf(&b, `<text class="bar-value" x="%.0f" y="%.1f">%s of %s</text>`, labelW+track+10, y+12, Comma(int64(it.Value)), Comma(int64(it.Total)))
		}
		if it.Note != "" {
			fmt.Fprintf(&b, `<text class="bar-note" x="%.0f" y="%.1f">%s</text>`, labelW, y+29, html.EscapeString(it.Note))
		}
	}
	return SVG(fmt.Sprintf(`<svg class="chart" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">%s</svg>`,
		w, h, html.EscapeString(orDefault(label, "progress")), b.String()))
}

// Panel is one small multiple: a title, the latest value, its volume note and a 12-week line.
type Panel struct {
	Title  string
	Value  string
	Note   string
	Values []float64
	Color  string
	Href   string // the panel opens this page when set
}

// SmallMultiples lays panels out as a grid of titled sparklines sharing one time axis.
func SmallMultiples(panels []Panel) SVG {
	var b strings.Builder
	b.WriteString(`<div class="multiples">`)
	for i, p := range panels {
		color := p.Color
		if color == "" {
			color = seriesAt(i)
		}
		tag, href := "div", ""
		if p.Href != "" {
			tag, href = "a", ` href="`+html.EscapeString(p.Href)+`"`
		}
		note := html.EscapeString(p.Note) // the note is cut to one line: its title holds it whole
		fmt.Fprintf(&b, `<%s class="multiple"%s style="--metric:%s"><span class="mu-title">%s</span><b>%s</b><em title="%s">%s</em>%s</%s>`,
			tag, href, color, html.EscapeString(p.Title), html.EscapeString(p.Value), note, note, Spark(p.Values, 160, 36, color), tag)
	}
	b.WriteString(`</div>`)
	return SVG(b.String())
}

// seriesAt is the i-th categorical color, cycling.
func seriesAt(i int) string { return SERIES[((i%len(SERIES))+len(SERIES))%len(SERIES)] }

// SeriesAt exposes the cycle to the render step (legends match the marks).
func SeriesAt(i int) string { return seriesAt(i) }

// axisKind maps a value formatter onto its tick formatter: money ticks keep the "$".
func axisKind(kind string) string {
	if kind == "money" {
		return "moneyaxis"
	}
	return "axis"
}

// labelEvery thins x labels so they never collide at the drawing's width.
func labelEvery(n int, w float64) int {
	per := w / float64(max(n, 1))
	switch {
	case per >= 40:
		return 1
	case per >= 22:
		return 2
	case per >= 14:
		return 3
	}
	return 4
}

func at(vals []float64, i int) float64 {
	if i < len(vals) {
		return vals[i]
	}
	return 0
}

func orF(v, def float64) float64 {
	if v <= 0 {
		return def
	}
	return v
}

// WidgetLine is LineChart drawn at a widget's own width and height (same marks and classes).
func WidgetLine(values []float64, labels []string, opts LineOpts, w, h float64) SVG {
	return lineChartAt(values, labels, opts, w, h)
}

// WidgetBars is HBarChart drawn at a widget's own width; the label column narrows with it.
func WidgetBars(items []BarItem, opts BarOpts, w float64) SVG {
	return hBarChartAt(items, opts, w)
}
