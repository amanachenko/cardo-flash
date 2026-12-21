package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// suggestFetcher is one week's reach, who has used what, and each artifact's users by area.
type suggestFetcher struct {
	Fetcher
	reach  []domain.ArtifactWeek
	tried  map[string]bool // artifact names this person has used
	area   string
	inArea map[string]int // artifact -> people in the person's area who use it
}

func (f suggestFetcher) Reach(context.Context, domain.Week) ([]domain.ArtifactWeek, error) {
	return f.reach, nil
}

func (f suggestFetcher) FirstUses(_ context.Context, artifact, _ string) (map[string]domain.Week, error) {
	if f.tried[artifact] {
		return map[string]domain.Week{"me": "2026-W10"}, nil
	}
	return map[string]domain.Week{}, nil
}

func (f suggestFetcher) PersonArea(context.Context, string) (string, error) { return f.area, nil }

func (f suggestFetcher) AreaFacts(context.Context, domain.Week) ([]domain.TeamFacts, error) {
	return nil, nil
}

func (f suggestFetcher) AreaAdoption(_ context.Context, _ domain.Week, artifact, _ string) ([]domain.TeamAdoption, error) {
	if n := f.inArea[artifact]; n > 0 {
		return []domain.TeamAdoption{{Team: f.area, Using: n, Active: 12}}, nil
	}
	return nil, nil
}

// The suggestion names what the person's own area took up, or what the organization made its own,
// never just whatever is most used elsewhere, an instructions file or one of Claude Code's own.
func TestSuggestionIsFromTheAreaOrTheOrganization(t *testing.T) {
	ctx := context.Background()
	reach := []domain.ArtifactWeek{
		{Artifact: "Explore", Kind: "subagent", People: 40, IsBuiltin: true},
		{Artifact: "acme-standards-v3.md", Kind: "instructions", People: 33, IsOrg: true},
		{Artifact: "sentry", Kind: "mcp", People: 28},
		{Artifact: "acme-review", Kind: "skill", People: 20, IsOrg: true},
		{Artifact: "deploy-check", Kind: "command", People: 22},
	}
	for _, c := range []struct {
		name   string
		tried  map[string]bool
		inArea map[string]int
		want   string
	}{
		{"the area's tool comes first", nil, map[string]int{"deploy-check": 9}, "9 people in your area (Payments) use deploy-check."},
		{"else the organization's own", nil, nil, "20 people here use acme-review, one of the organization's own."},
		{"else nothing", map[string]bool{"acme-review": true}, nil, ""},
	} {
		f := suggestFetcher{reach: reach, tried: c.tried, area: "Payments", inArea: c.inArea}
		got, err := suggestionFor(ctx, f, mapSettings{}, "me", "2026-W17")
		if err != nil {
			t.Fatal(err)
		}
		if c.want == "" && got != "" || c.want != "" && !strings.Contains(strings.NewReplacer("<b>", "", "</b>", "").Replace(got), c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
		for _, never := range []string{"Explore", "acme-standards-v3.md", "sentry"} {
			if strings.Contains(got, never) {
				t.Errorf("%s: suggested %s: %q", c.name, never, got)
			}
		}
	}
}
