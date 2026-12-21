package web

// The screens are designed in the app on the demo data, with before/after screenshots in the
// pull request, and app.css is the source of truth; these tests keep it and the templates sound.

import (
	"html/template"
	"strings"
	"testing"
)

// The stylesheet must be well formed: one unbalanced brace silently drops every rule after it.
func TestEmbeddedCSSIsBalanced(t *testing.T) {
	css, err := FS.ReadFile("assets/app.css")
	if err != nil {
		t.Fatalf("read the embedded CSS: %v", err)
	}
	depth, line := 0, 1
	inComment := false
	s := string(css)
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\n':
			line++
		case inComment:
			if strings.HasPrefix(s[i:], "*/") {
				inComment, i = false, i+1
			}
		case strings.HasPrefix(s[i:], "/*"):
			inComment, i = true, i+1
		case s[i] == '{':
			depth++
		case s[i] == '}':
			depth--
			if depth < 0 {
				t.Fatalf("app.css line %d: a closing brace with no opening one", line)
			}
		}
	}
	if depth != 0 || inComment {
		t.Fatalf("app.css ends with %d unclosed braces (comment open: %v)", depth, inComment)
	}
}

// The templates must parse: a screen that does not parse is not a screen.
func TestEveryScreenTemplateParses(t *testing.T) {
	for _, name := range []string{"overview", "artifacts", "artifact", "delivery", "settings", "me", "measure", "spend", "workflow", "timeline", "notcollected", "registry", "change"} {
		if _, err := Page(name); err != nil {
			t.Errorf("template %s: %v", name, err)
		}
	}
}

// A series token reaches a style attribute; anything else is dropped, never written raw.
func TestCSSVarPassesOnlySeriesTokens(t *testing.T) {
	f := Funcs["cssvar"].(func(string) template.CSS)
	if got := f("var(--series-3-soft)"); got != "var(--series-3-soft)" {
		t.Errorf("series token = %q", got)
	}
	for _, bad := range []string{"red;background:url(x)", "var(--a);x:y", "expression(1)", ""} {
		if got := f(bad); got != "" {
			t.Errorf("cssvar(%q) = %q, want empty", bad, got)
		}
	}
}

// studioScope is the one prefix every Studio rule carries, so Classic is never touched.
const studioScope = `html[data-design="studio"]`

// stripCSSComments removes /* */ comments so braces and selectors can be read plainly.
func stripCSSComments(s string) string {
	for {
		i := strings.Index(s, "/*")
		if i < 0 {
			return s
		}
		j := strings.Index(s[i+2:], "*/")
		if j < 0 {
			return s[:i]
		}
		s = s[:i] + s[i+2+j+2:]
	}
}

// Studio is loaded only for the studio design, so it must be embedded and well formed.
func TestStudioCSSIsEmbeddedAndBalanced(t *testing.T) {
	css, err := FS.ReadFile("assets/studio.css")
	if err != nil {
		t.Fatalf("read the embedded Studio CSS: %v", err)
	}
	s := stripCSSComments(string(css))
	if strings.TrimSpace(s) == "" {
		t.Fatal("studio.css is empty")
	}
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth < 0 {
				t.Fatalf("studio.css: a closing brace with no opening one (offset %d)", i)
			}
		}
	}
	if depth != 0 {
		t.Fatalf("studio.css ends with %d unclosed braces", depth)
	}
	for _, bad := range []string{"@import", "url(", "http://", "https://"} {
		if strings.Contains(s, bad) {
			t.Errorf("studio.css must not contain %q: no external fetches", bad)
		}
	}
}

// Every Studio selector starts with the scope, outside @media and @supports wrappers, whose
// inner rules are checked the same way.
func TestStudioCSSEverySelectorIsScoped(t *testing.T) {
	css, err := FS.ReadFile("assets/studio.css")
	if err != nil {
		t.Fatalf("read the embedded Studio CSS: %v", err)
	}
	s := stripCSSComments(string(css))
	var prelude strings.Builder
	var wrappers []bool // true for an @media/@supports block, false for a rule body
	rules := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '{':
			head := strings.TrimSpace(prelude.String())
			prelude.Reset()
			if strings.HasPrefix(head, "@media") || strings.HasPrefix(head, "@supports") {
				wrappers = append(wrappers, true)
				continue
			}
			if strings.HasPrefix(head, "@") {
				t.Errorf("studio.css: unexpected at-rule %q (only @media and @supports are allowed)", head)
			}
			inBody := len(wrappers) > 0 && !wrappers[len(wrappers)-1]
			wrappers = append(wrappers, false)
			if inBody {
				continue
			}
			rules++
			for _, sel := range strings.Split(head, ",") {
				if sel = strings.TrimSpace(sel); !strings.HasPrefix(sel, studioScope) {
					t.Errorf("studio.css: selector %q is not scoped under %s", sel, studioScope)
				}
			}
		case '}':
			if len(wrappers) > 0 {
				wrappers = wrappers[:len(wrappers)-1]
			}
			prelude.Reset()
		case ';':
			if len(wrappers) == 0 || wrappers[len(wrappers)-1] {
				prelude.Reset()
			}
		default:
			if len(wrappers) == 0 || wrappers[len(wrappers)-1] {
				prelude.WriteByte(c)
			}
		}
	}
	if rules == 0 {
		t.Fatal("studio.css has no rules")
	}
}
