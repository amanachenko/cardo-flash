package web

// Event lines (UI.md screen rule 5): every chart over weeks draws the organization's changes —
// a rollout, a hand entry, an artifact's first week — as a solid line at its week with a filled
// label above the plot naming it ("acme-review", "Team event"). The event color is used for
// nothing else, so a change never reads as a data series. Labels step to a second row when they
// would collide; a change with no room for a label keeps a dot, and every change is named in full
// in the hover tooltip for its week.
//
// Chart text is sized in screen pixels (app.js sets --k, the drawing's units per pixel), so the
// layout here assumes one unit per pixel and app.js lays the labels out again once --k is known:
// it measures each label, fits its pill and redoes the rows. Each pill carries what that needs
// (its line's x, the plot's left, right and top).

import (
	"fmt"
	"html"
	"sort"
	"strings"
)

// Mark is one change drawn on a chart over weeks: the index of its week among the chart's
// labels, what it was (the tooltip's text), a short name for the label above the plot, and its
// kind ("first" | "rollout" | "change" | "hand entry").
type Mark struct {
	Index int
	Label string
	Short string
	Kind  string
}

// hoverMark is a mark in the hover layer: app.js lists the week's marks under its heading.
type hoverMark struct {
	Index int    `json:"i"`
	Label string `json:"l"`
	Kind  string `json:"k,omitempty"`
}

// Event label geometry, in drawing units: two rows of pills above the plot.
const (
	pillH   = 16.0
	pillGap = 4.0
)

// markRoom is the extra top padding a chart takes when it has marks: room for the second row
// of labels. The first row fits in the padding every chart already has.
func markRoom(marks []Mark) float64 {
	if len(marks) == 0 {
		return 0
	}
	return pillH + pillGap
}

// drawMarks writes one line per week that has a change (several changes in one week share the
// line and the label reads "acme-review +1") and returns the marks for the hover layer. x maps
// an index to the drawing's x; top and bottom are the plot's edges; left and right bound the
// labels. A mark outside the chart's weeks is dropped.
func drawMarks(b *strings.Builder, marks []Mark, n int, x func(int) float64, top, bottom, left, right float64) []hoverMark {
	var out []hoverMark
	type week struct {
		idx    int
		shorts []string
		first  bool
	}
	byIdx := map[int]*week{}
	for _, m := range marks {
		if m.Index < 0 || m.Index >= n {
			continue
		}
		out = append(out, hoverMark{Index: m.Index, Label: m.Label, Kind: m.Kind})
		w := byIdx[m.Index]
		if w == nil {
			w = &week{idx: m.Index, first: true}
			byIdx[m.Index] = w
		}
		short := m.Short
		if short == "" {
			short = m.Label
		}
		if m.Kind == "first" {
			short = "first use"
		} else {
			w.first = false
		}
		w.shorts = append(w.shorts, short)
	}
	weeks := make([]*week, 0, len(byIdx))
	for _, w := range byIdx {
		weeks = append(weeks, w)
	}
	sort.Slice(weeks, func(i, j int) bool { return weeks[i].idx < weeks[j].idx })
	// A narrow chart (an Overview widget) gets shorter labels.
	maxChars := 24
	if right-left < 420 {
		maxChars = 14
	}
	ends := [2]float64{-1e9, -1e9}
	for _, w := range weeks {
		cx := x(w.idx)
		cls := ""
		if w.first {
			cls = " k-first"
		}
		text := shortLabel(w.shorts[0], maxChars)
		if len(w.shorts) > 1 {
			text = shortLabel(w.shorts[0], maxChars-3) + fmt.Sprintf(" +%d", len(w.shorts)-1)
		}
		pw := float64(len([]rune(text)))*6.1 + 14
		// The pill centers on its line, held inside the plot's width.
		x0 := min(max(cx-pw/2, left), right-pw)
		row := -1
		switch {
		case x0 >= ends[0]+pillGap:
			row = 0
		case x0 >= ends[1]+pillGap:
			row = 1
		}
		lineTop := top
		if row >= 0 {
			ends[row] = x0 + pw
			py := top - pillGap - pillH - float64(row)*(pillH+pillGap)
			lineTop = py + pillH
			fmt.Fprintf(b, `<line class="ev-mark%s" x1="%.1f" y1="%.0f" x2="%.1f" y2="%.0f"/>`, cls, cx, lineTop, cx, bottom)
			fmt.Fprintf(b, `<g class="ev-pill%s" data-x="%.1f" data-l="%.0f" data-r="%.0f" data-t="%.0f"><rect x="%.1f" y="%.0f" width="%.1f" height="%.0f" rx="%.0f"/><text x="%.1f" y="%.1f" text-anchor="middle">%s</text></g>`,
				cls, cx, left, right, top, x0, py, pw, pillH, pillH/2, x0+pw/2, py+pillH/2, html.EscapeString(text))
			continue
		}
		fmt.Fprintf(b, `<line class="ev-mark%s" x1="%.1f" y1="%.0f" x2="%.1f" y2="%.0f"/>`, cls, cx, lineTop, cx, bottom)
		fmt.Fprintf(b, `<circle class="ev-dot%s" cx="%.1f" cy="%.0f" r="4"/>`, cls, cx, lineTop)
	}
	return out
}

// shiftMarks moves every mark one week right: a chart that pads its series at the front draws
// each week one place later.
func shiftMarks(marks []Mark) []Mark {
	out := make([]Mark, len(marks))
	for i, m := range marks {
		m.Index++
		out[i] = m
	}
	return out
}
