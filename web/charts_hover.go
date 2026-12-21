package web

// The hover layer's data. A chart over weeks (a line, several lines, stacked bars) carries every
// value it plots in a data-chart attribute: the x of each label, and per series its name, color,
// formatted values and the y of each point, all in the drawing's own viewBox units. app.js reads
// it to draw a crosshair that snaps to the nearest week and one tooltip listing every series
// there, by pointer and by keyboard (the chart is focusable; arrow keys move the week). Marks
// that stand alone (a bar, a cell, a dot) keep their value in a <title>, which app.js turns into
// the same tooltip.

import (
	"encoding/json"
	"html"
	"math"
)

type hoverSeries struct {
	Name   string     `json:"n"`
	Color  string     `json:"c"`
	Values []string   `json:"v"` // formatted; "" where the series has no value
	Y      []*float64 `json:"y,omitempty"`
}

type hoverData struct {
	X      []float64     `json:"x"`
	Labels []string      `json:"l"`
	Series []hoverSeries `json:"s"`
	Marks  []hoverMark   `json:"m,omitempty"` // the changes at each week (charts_marks.go)
	Top    float64       `json:"t"`
	Bottom float64       `json:"b"`
}

// hoverAttr is the data-chart attribute (leading space included) plus tabindex, so the chart
// takes keyboard focus.
func hoverAttr(d hoverData) string {
	for i := range d.X {
		d.X[i] = math.Round(d.X[i]*10) / 10
	}
	b, err := json.Marshal(d)
	if err != nil {
		return ""
	}
	return ` tabindex="0" data-chart="` + html.EscapeString(string(b)) + `"`
}

// yp is a point's y for the hover layer, rounded; nil when the value is missing.
func yp(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	r := math.Round(v*10) / 10
	return &r
}
