package ui

import "strings"

// KeyUIDesign is the settings key for the server-wide look of every page: classic (the default)
// or studio. It is read once per request by the page shell and written from Settings › Server.
const KeyUIDesign = "ui_design"

// The two designs. Classic is the app.css look; studio adds web/assets/studio.css on top of it.
const (
	DesignClassic = "classic"
	DesignStudio  = "studio"
)

// ParseDesign validates a design written to settings. "" means classic; an unknown value is
// refused (ok is false) so a typo never silently changes the look. The result is canonical.
func ParseDesign(v string) (design string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", DesignClassic:
		return DesignClassic, true
	case DesignStudio:
		return DesignStudio, true
	}
	return DesignClassic, false
}

// DesignOf is the design a stored value names. Unset or unknown is classic, so a page never
// fails to render because of a stored design it does not know.
func DesignOf(v string) string {
	d, _ := ParseDesign(v)
	return d
}
