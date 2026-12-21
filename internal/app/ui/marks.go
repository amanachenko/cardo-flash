package ui

import (
	"context"
)

// ChartMark is one change drawn on a weekly chart as a line with a label above it (UI.md screen
// rule 5): the index of its week among the chart's labels, the change in full for the tooltip
// ("7 Apr · acme-standards.md rolled out"), the short name on the label ("acme-standards", or
// "deploy-check changed" for a recorded change), and its kind ("first" | "rollout" | "change" |
// "hand entry").
type ChartMark struct {
	Index int
	Label string
	Short string
	Kind  string
}

// changes reads the organization's changes (rollouts, recorded changes and hand entries) for the
// event lines; nil when the store keeps no timeline or the read fails, so a chart simply draws
// none.
func changes(ctx context.Context, f any) []marker {
	src, ok := f.(TimelineSource)
	if !ok {
		return nil
	}
	ms, err := timelineMarkers(ctx, src)
	if err != nil {
		return nil
	}
	return ms
}

// marksOn places changes on a chart whose labels are week tags ("W14"). A change in a week the
// chart does not show is left out. The charts span at most a quarter, so a tag names one week.
func marksOn(ms []marker, labels []string) []ChartMark {
	if len(ms) == 0 || len(labels) == 0 {
		return nil
	}
	idx := make(map[string]int, len(labels))
	for i, l := range labels {
		if _, dup := idx[l]; !dup && l != "" {
			idx[l] = i
		}
	}
	var out []ChartMark
	for _, m := range ms {
		i, ok := idx[weekTag(m.week)]
		if !ok {
			continue
		}
		label := m.m.Day + " · " + m.title
		if m.m.What != "" {
			label = m.m.Day + " · " + m.m.What + ": " + m.title
		}
		out = append(out, ChartMark{Index: i, Label: label, Short: m.short, Kind: m.m.Kind})
	}
	return out
}

// marks is the widget page's changes, read once per page.
func (e *widgetEnv) marks(labels []string) []ChartMark {
	if !e.changesRead {
		e.changes, e.changesRead = changes(e.ctx, e.f), true
	}
	return marksOn(e.changes, labels)
}

// attachMarks gives a widget's weekly chart its event lines. Charts over something other than
// weeks (bars, a heatmap, a funnel) carry none.
func (e *widgetEnv) attachMarks(w *Widget) {
	if w.Line != nil && w.Line.Marks == nil {
		w.Line.Marks = e.marks(w.Line.Labels)
	}
	if c := w.Chart; c != nil {
		switch c.Type {
		case "line":
			if c.Line.Marks == nil {
				c.Line.Marks = e.marks(c.Line.Labels)
			}
		case "stack", "area":
			if c.Marks == nil {
				c.Marks = e.marks(c.Labels)
			}
		}
	}
}
