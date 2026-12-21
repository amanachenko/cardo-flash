package ui

import (
	"context"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

func TestThirdPartyIsALabelOnHomeGrownOnly(t *testing.T) {
	ctx := context.Background()
	re := thirdPartyPattern(ctx, mapSettings{})
	for _, c := range []struct {
		scope, name, want string
	}{
		{rollup.ScopeHome, "github", ScopeThird},
		{rollup.ScopeHome, "stripe-docs", ScopeThird},
		{rollup.ScopeHome, "deploy-check", rollup.ScopeHome},
		{rollup.ScopeHome, "githubby", rollup.ScopeHome}, // a whole name or a suffix, never a prefix of a longer word
		{rollup.ScopeOrg, "github", rollup.ScopeOrg},     // the organization rolled it out: org wins
		{rollup.ScopeBuiltin, "Explore", rollup.ScopeBuiltin},
		{rollup.ScopeOther, "other", rollup.ScopeOther},
	} {
		if got := shownScope(c.scope, c.name, re); got != c.want {
			t.Errorf("shownScope(%s, %s) = %s, want %s", c.scope, c.name, got, c.want)
		}
	}

	own := thirdPartyPattern(ctx, mapSettings{KeyThirdParty: `^acme-vendor$`})
	if shownScope(rollup.ScopeHome, "github", own) != rollup.ScopeHome || shownScope(rollup.ScopeHome, "acme-vendor", own) != ScopeThird {
		t.Error("the organization's own pattern replaces the default")
	}
	if thirdPartyPattern(ctx, mapSettings{KeyThirdParty: `(`}) != nil {
		t.Error("a pattern that does not compile names nothing")
	}
}

// A public name used by fewer than five people still points at them: it folds like any home-grown
// name, and the label never brings it back.
func TestThirdPartyBelowTheFloorStaysFolded(t *testing.T) {
	rows := rollup.Artifacts([]domain.ArtifactWeek{
		{Artifact: "github", Kind: "mcp", People: 9},
		{Artifact: "sentry", Kind: "mcp", People: 3},
	}, 5)
	re := thirdPartyPattern(context.Background(), mapSettings{})
	var names []string
	for _, r := range rows {
		names = append(names, r.Artifact+"/"+shownScope(r.Scope, r.Artifact, re))
	}
	if len(names) != 2 || names[0] != "github/third" || names[1] != "other/other" {
		t.Fatalf("rows = %v, want github labelled third-party and sentry folded into other", names)
	}
}
