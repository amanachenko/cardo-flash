// Package web holds the UI assets embedded in the binary, so the server stays one static file:
// the CSS, a small enhancement script, and Go templates with no build step and no Node. The
// screens are designed in the app, on the demo data, and app.css is the source of truth.
package web

import (
	"embed"
	"fmt"
	"html"
	"html/template"
	"io/fs"
	"os"
	"regexp"
	"strings"
)

//go:embed templates/*.html assets/*
var FS embed.FS

// devDir is CARDO_FLASH_WEB_DIR: when set, templates and assets are read from that folder on
// every request instead of from the binary, so a template or CSS edit shows on refresh. For UI
// development only; a release never sets it.
var devDir = os.Getenv("CARDO_FLASH_WEB_DIR")

// Dev reports whether templates and assets come from disk (CARDO_FLASH_WEB_DIR).
func Dev() bool { return devDir != "" }

// source is where templates and assets are read from: the embedded files, or devDir.
func source() fs.FS {
	if devDir != "" {
		return os.DirFS(devDir)
	}
	return FS
}

// Assets is the static asset subtree (/assets/*): the CSS and the small enhancement script.
func Assets() fs.FS {
	sub, _ := fs.Sub(source(), "assets")
	return sub
}

// Chrome is the page shell every screen shares: the rail, the topbar and the week picker. The
// handlers fill it once per request.
type Chrome struct {
	Title        string      // <title>
	Crumb        string      // "artifacts / command / deploy-check"
	CrumbLinks   []CrumbLink // the crumb's parts; every part but the last links to its page
	Active       string      // nav key: overview | artifacts | delivery | settings | me
	NoWeek       bool        // a page that does not change with the week: no week picker
	NavActive    string      // the counts in the rail
	NavArtifacts string
	NavDelivery  string
	ServerName   string
	ServerID     string
	WeekLabel    string // "Week 45"
	WeekDates    string // "3–9 Nov"
	WeekPrev     string // URL
	WeekNext     string // URL
	WeekTag      string // "W45"
	DBTag        string // "DB 214 MB"
	Version      string
	// Demo is true when this page reads a demo database; DemoAvailable shows the picker.
	Demo          bool
	DemoAvailable bool
	// DemoName and DemoTitle name the dataset this page reads; DemoInvented is true for a seeded
	// scenario (made-up people) rather than imported transcripts. DemoChoices fill the picker.
	DemoName     string
	DemoTitle    string
	DemoInvented bool
	DemoChoices  []DemoChoice
	// ShowDelivery puts Delivery in the nav: only once a git adapter supplies merges and reverts.
	// Before that its useful part (commits and cost per repository) is on Spend.
	ShowDelivery bool
	// Design is "classic" or "studio" (the server-wide setting ui_design). Studio adds
	// /assets/studio.css and sets data-design on <html>; every other page is the same.
	Design string
}

// PanelHead is the "panelhead" partial's data (see the head template function).
type PanelHead struct {
	Icon, Title, Info string
	Href, Link        string
}

// DemoChoice is one entry of the demo picker. Label is what the picker shows: "Invented data ·
// Acme" for a seeded organization, so the marker stays in the top bar on every page.
type DemoChoice struct {
	Name, Title, Label string
}

// CrumbLink is one part of the topbar crumb. Href is empty for the page itself.
type CrumbLink struct {
	Text, Href string
}

// Page parses one screen's templates against the shared layout, which also holds the partials
// every screen draws with ("panelhead", "breakdown", "stats").
func Page(name string) (*template.Template, error) {
	return template.New(name).Funcs(Funcs).ParseFS(source(), "templates/layout.html", "templates/"+name+".html")
}

// Funcs are the template helpers. The chart renderers (Spark, LineChart, BeforeAfterChart,
// HBarChart) are called from the handler's
// render step, which passes finished SVG into the templates; the templates stay markup.
var Funcs = template.FuncMap{
	// safe writes a fragment the view built (already escaped or a number); html/template
	// function arguments want an exact type, so the parameter is any.
	"safe": func(v any) template.HTML { return template.HTML(fmt.Sprint(v)) },
	"svg":  func(s webSVG) template.HTML { return template.HTML(s) },
	// plain drops the markup from a fragment the view built (bold volumes) where a line must
	// stay one weight.
	"plain": func(v any) string { return tagRe.ReplaceAllString(html.UnescapeString(fmt.Sprint(v)), "") },
	// cssvar passes a series token ("var(--series-3)", "var(--series-3-soft)") into a style
	// attribute. html/template rejects any value with "(" there (it writes ZgotmplZ), so the
	// token is checked against the one shape the views produce and anything else is dropped.
	"cssvar": func(v string) template.CSS {
		if cssVarRe.MatchString(v) {
			return template.CSS(v)
		}
		return ""
	},
	// head is a panel heading's data for the "panelhead" partial: icon, title, the definition
	// behind the ⓘ, and an optional link (href, text).
	"head": func(icon, title, info string, link ...string) PanelHead {
		h := PanelHead{Icon: icon, Title: title, Info: info}
		if len(link) == 2 {
			h.Href, h.Link = link[0], link[1]
		}
		return h
	},
	// dict hands a partial several values by name: (dict "Help" .VM.Help "SVGs" .HelpSVGs). An
	// odd count or a key that is not a string is a template bug, reported as an error.
	"dict": func(kv ...any) (map[string]any, error) {
		if len(kv)%2 != 0 {
			return nil, fmt.Errorf("dict: odd number of arguments")
		}
		m := make(map[string]any, len(kv)/2)
		for i := 0; i < len(kv); i += 2 {
			k, ok := kv[i].(string)
			if !ok {
				return nil, fmt.Errorf("dict: key %v is not a string", kv[i])
			}
			m[k] = kv[i+1]
		}
		return m, nil
	},
	// barw is a breakdown bar's width as a style value: a share from 0 to 1, clamped.
	"barw": func(share float64) template.CSS {
		switch {
		case share < 0 || share != share:
			share = 0
		case share > 1:
			share = 1
		}
		return template.CSS(fmt.Sprintf("width:%.1f%%", share*100))
	},
	// navattr opens a measure drill-down in the side drawer and navigates anywhere else.
	"navattr": func(href string) template.HTMLAttr {
		attr := "data-nav"
		if strings.HasPrefix(href, "/measure/") {
			attr = "data-drawer"
		}
		return template.HTMLAttr(attr + `="` + template.HTMLEscapeString(href) + `"`)
	},
}

// cssVarRe is the only CSS value cssvar lets through: one custom-property reference.
var cssVarRe = regexp.MustCompile(`^var\(--[a-z0-9-]+\)$`)

// tagRe matches an HTML tag.
var tagRe = regexp.MustCompile(`<[^>]*>`)

// webSVG is the chart renderer output alias for the FuncMap above.
type webSVG = template.HTML
