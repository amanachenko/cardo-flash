package web

// The Timeline's picture: the window's weeks across, one lane per source of change, a dot per
// change at its day. A rollout's or a change's dot opens its page; every dot names its change on
// hover. A change that shares its week with another wears a ring; a Claude Code version
// that read clearly less from cache is drawn in red. Each label sits right above or right below
// its dot, whichever row is free; where both are taken, the earlier label is cut short so no two
// labels run into each other.

import (
	"fmt"
	"html"
	"strings"
)

// Lane is one row of the timeline picture.
type Lane struct {
	Name string
	Dots []LaneDot
}

// LaneDot is one change in a lane: Pos is weeks from the window's first Monday.
type LaneDot struct {
	Pos   float64
	Label string
	Tip   string
	Href  string
	Warn  bool
	Alert bool
}

// laneColors are the lanes' dot colors in order: Claude Code, rollouts, changes, hand entries.
var laneColors = []string{"var(--muted)", "var(--series-1)", "var(--series-2)", "var(--series-3)"}

// Label geometry, in the picture's units: a character's width at the label size, the padding a
// label keeps from the next, and the longest label before it is cut.
const (
	laneCharW  = 6.2
	laneGap    = 6.0
	laneMaxLen = 50
)

// laneLabel is one dot's label once laid out: its row (0 above the line, 1 below), its extent and
// whether it ends at its dot (near the right edge) instead of starting there.
type laneLabel struct {
	text   string
	cx     float64
	x0, x1 float64
	row    int
	endAt  bool
}

// laneWidth is a label's width.
func laneWidth(text string) float64 { return float64(len([]rune(text))) * laneCharW }

// layoutLabels places each dot's label in the row where it fits, then cuts any label that would
// still run into the next one in its row.
func layoutLabels(dots []LaneDot, x func(float64) float64, left, right float64) []laneLabel {
	out := make([]laneLabel, len(dots))
	ends := [2]float64{-1e9, -1e9}
	for i, d := range dots {
		l := laneLabel{text: shortLabel(d.Label, laneMaxLen), cx: x(d.Pos)}
		w := laneWidth(l.text)
		l.x0, l.x1 = l.cx-4, l.cx-4+w // a label starts just left of its dot's middle
		if l.x1 > right && l.cx+4-w >= left {
			l.x0, l.x1, l.endAt = l.cx+4-w, l.cx+4, true
		}
		switch {
		case l.x0 >= ends[0]+laneGap:
			l.row = 0
		case l.x0 >= ends[1]+laneGap:
			l.row = 1
		case ends[1] < ends[0]:
			l.row = 1
		}
		ends[l.row] = l.x1
		out[i] = l
	}
	// Cut: within a row, a label stops short of the next one.
	for row := 0; row < 2; row++ {
		prev := -1
		for i := range out {
			if out[i].row != row {
				continue
			}
			if prev >= 0 && out[prev].x1 > out[i].x0-laneGap {
				if out[i].endAt { // the later label ends at its dot: cut it from the left
					out[i].text = fitLabel(dots[i].Label, out[i].x1-(out[prev].x1+laneGap))
					out[i].x0 = out[i].x1 - laneWidth(out[i].text)
				} else {
					out[prev].text = fitLabel(dots[prev].Label, out[i].x0-laneGap-out[prev].x0)
					out[prev].x1 = out[prev].x0 + laneWidth(out[prev].text)
				}
			}
			prev = i
		}
	}
	return out
}

// fitLabel cuts a label to the width it has; under three characters it shows nothing, and the
// dot keeps the whole title on hover.
func fitLabel(s string, width float64) string {
	n := int(width / laneCharW)
	if n < 3 {
		return ""
	}
	return shortLabel(s, min(n, laneMaxLen))
}

// TimelineChart draws the lanes over the week labels.
func TimelineChart(labels []string, lanes []Lane, label string) SVG {
	const w, pl, pr, pt, laneH, pb = 760.0, 104.0, 16.0, 4.0, 60.0, 30.0
	n := max(len(labels), 1)
	h := pt + laneH*float64(len(lanes)) + pb
	ww := (w - pl - pr) / float64(n)
	x := func(pos float64) float64 { return pl + pos*ww }
	var b strings.Builder
	// Week columns: a line at each Monday, the week's tag under its middle.
	for i := 0; i <= n; i++ {
		fmt.Fprintf(&b, `<line class="grid" x1="%.1f" y1="%.0f" x2="%.1f" y2="%.0f"/>`, x(float64(i)), pt, x(float64(i)), h-pb)
	}
	for i, l := range labels {
		fmt.Fprintf(&b, `<text x="%.1f" y="%.0f" text-anchor="middle">%s</text>`, x(float64(i)+0.5), h-pb+18, html.EscapeString(l))
	}
	for li, lane := range lanes {
		top := pt + laneH*float64(li)
		mid := top + laneH/2
		color := laneColors[li%len(laneColors)]
		fmt.Fprintf(&b, `<text class="lane-name" x="0" y="%.0f">%s</text>`, mid+4, html.EscapeString(lane.Name))
		fmt.Fprintf(&b, `<line class="lane-base" x1="%.0f" y1="%.0f" x2="%.0f" y2="%.0f"/>`, pl, mid, w-pr, mid)
		labels := layoutLabels(lane.Dots, x, pl, w-pr)
		for i, d := range lane.Dots {
			l := labels[i]
			open, close := "<g class=\"lane-dot\">", "</g>"
			if d.Href != "" {
				open = fmt.Sprintf(`<a class="lane-dot" href="%s">`, html.EscapeString(d.Href))
				close = "</a>"
			}
			b.WriteString(open)
			fmt.Fprintf(&b, `<title>%s</title>`, html.EscapeString(d.Tip))
			if d.Warn {
				fmt.Fprintf(&b, `<circle class="lane-warn" cx="%.1f" cy="%.0f" r="9"/>`, l.cx, mid)
			}
			fill, cls := color, "lane-label"
			if d.Alert {
				fill, cls = "var(--bad)", "lane-label lane-alert"
			}
			fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.0f" r="5" style="fill:%s"/>`, l.cx, mid, fill)
			if l.text != "" {
				ly := mid - 11 // above the line
				if l.row == 1 {
					ly = mid + 20 // below it
				}
				if l.endAt {
					fmt.Fprintf(&b, `<text class="%s" x="%.1f" y="%.0f" text-anchor="end">%s</text>`, cls, l.cx+4, ly, html.EscapeString(l.text))
				} else {
					fmt.Fprintf(&b, `<text class="%s" x="%.1f" y="%.0f">%s</text>`, cls, l.cx-4, ly, html.EscapeString(l.text))
				}
			}
			b.WriteString(close)
		}
	}
	return SVG(fmt.Sprintf(`<svg class="chart timeline-chart" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">%s</svg>`,
		w, h, html.EscapeString(label), b.String()))
}

// shortLabel cuts a label to n characters with an ellipsis; the whole title is on hover.
func shortLabel(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}
