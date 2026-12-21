package mcp

// The two reference resources. flash://definitions is generated from the same measure builder
// the Overview uses (label, one-line definition, tooltip definition, unit, volume), so it cannot
// drift from the screens; flash://privacy states the floor with the value currently in effect.

import (
	"context"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/amanachenko/cardo-flash/internal/app/delivery"
	"github.com/amanachenko/cardo-flash/internal/app/ui"
)

const (
	uriDefinitions = "flash://definitions"
	uriPrivacy     = "flash://privacy"
)

func (s *Server) addResources() {
	s.srv.AddResource(&sdk.Resource{URI: uriDefinitions, Name: "definitions", Title: "Measure definitions",
		Description: "What every Overview measure, artifact column and delivery number means, with its unit and volume.",
		MIMEType:    "text/markdown"}, s.readDefinitions)
	s.srv.AddResource(&sdk.Resource{URI: uriPrivacy, Name: "privacy", Title: "Privacy floor",
		Description: "The min-group-size floor and the 'other' fold every tool applies.",
		MIMEType:    "text/markdown"}, s.readPrivacy)
}

func markdown(uri, body string) *sdk.ReadResourceResult {
	return &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{{URI: uri, MIMEType: "text/markdown", Text: body}}}
}

func (s *Server) readDefinitions(ctx context.Context, _ *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
	week := ui.CurrentWeek(s.deps.Clock.Now())
	v, err := ui.OverviewView(ctx, s.deps.Clock, s.deps.Fetch, s.deps.Enroll, s.deps.Settings, week)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("# cardo-flash measure definitions\n\n")
	b.WriteString("Every number is per ISO week and per fleet, artifact, team or repository — never per person. ")
	b.WriteString("Every rate is shown with the volume it was computed from. \"" + ui.CopyNotObserved + "\" means nobody collected the signal; it is not zero. ")
	b.WriteString("Zero money while tokens ran reads \"" + ui.CopyUnpriced + "\", never $0.00.\n\n")
	b.WriteString("## Overview measures (tools: overview, measure, spend, workflow)\n\n")
	b.WriteString("| key | label | unit | rate | volume | definition |\n|---|---|---|---|---|---|\n")
	for _, m := range v.Measures {
		def := m.Sub
		if m.Def != "" && m.Def != m.Sub {
			def += " — " + m.Def
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %t | %s | %s |\n", m.Key, m.Label, m.Unit, ui.IsRate(m.Unit, m.Key), m.VolumeLabel, cell(def))
	}
	b.WriteString(`
## Artifacts (tools: artifacts_list, artifact_detail)

- **kind**: skill, command, agent, MCP server, plugin or hook.
- **scope**: org (matches the org_artifacts patterns), home (home-grown), third (home-grown whose name matches the third_party_artifacts patterns: a public tool), builtin, or other (the fold of home-grown and third-party names below the floor).
- **people**: distinct people who used it in the week; **share of active** is people / active people.
- **uses**: invocations in the week. **first week**: the first week it was seen. **dead**: no use in the selected week.
- **did it help**: for each person who used it, their sessions with it against their other sessions in the same weeks; for an instructions file, which loads in every session, the 4 weeks before their first use against the 4 weeks after (the first-use week excluded). The did_it_help block names one main measure, chosen by kind or by the rollout's stated goal, and lists the others (retry loops, failed calls, compactions, cost per prompt, starting context) as other views. Each value is one anonymous person; ` + ui.CopyBACaption + `

## Delivery (tool: delivery)

Per repository, never per person: commits (volume: sessions), PRs opened and merged, median time to merge in hours (volume: merged PRs), revert rate (volume: merged PRs), cost per commit (volume: commits), Claude-assisted share (volume: commits or merged PRs). ` + delivery.RevertNote + `

## Teams and enrollment (tools: teams, enrollment_summary)

- **enrolled**: everyone bound to this server. **active**: sent at least one session this week. **no data**: enrolled, sent nothing.
- **teams**: people per team label, only for teams at or above the floor.
`)
	return markdown(uriDefinitions, b.String()), nil
}

func cell(s string) string { return strings.ReplaceAll(s, "|", "\\|") }

func (s *Server) readPrivacy(ctx context.Context, _ *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
	floor := ui.Floor(ctx, s.deps.Settings)
	body := fmt.Sprintf(`# cardo-flash privacy floor

Current floor (min_group_size): **%d** people. It can be raised in Settings, never set below 5.

- **No person is a row.** No tool returns a pseudonym, an email, a prompt, code or a path. The only per-person page is a developer's own /me link, which is not exposed here.
- **Artifacts.** A home-grown or third-party artifact used by fewer than %d people in the week has no named row. Its numbers are folded into one row named "other" with the count of names folded; the names themselves are not returned. Org and built-in artifacts are always named. artifact_detail on a name below the floor answers exactly as for a name nobody used ("not found"). In trend_12w, a week a home-grown name was below the floor reads 0.
- **Teams.** A team with fewer than %d people has no row at all. A larger team or area is left out too when the total minus the groups shown would be about fewer than the floor.
- **Repositories** are named; delivery numbers are per repository, never per author.
- **Rates carry volume.** A rate is always reported beside the count it was computed from, so a small denominator is visible.
- The floor is applied by the same view builders the admin screens use, before any data reaches a tool. Do not attempt to reconstruct folded names by differencing weeks, filters or totals.
`, floor, floor, floor)
	return markdown(uriPrivacy, body), nil
}
