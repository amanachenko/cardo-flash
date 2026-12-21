package ui

// The private /me figures and the Settings screen model. /me is the only per-person view in the
// product: it reads one person's own weeks against their own medians, and suggests one artifact
// only when at least five people use it, they are in this person's area or it is the
// organization's own, and this person has not used it. The Settings model carries statuses, never
// secret values.

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/enroll"
	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/port"
)

// SuggestionMinPeople is the fleet-size gate on the one suggestion (UI.md: only if at least 5
// people use it).
const SuggestionMinPeople = 5

// MeView builds the private page's data for one person: their own week, each number against
// their own 8-week median (never against other people), one suggestion at most, and the footer
// copy. code is the person's pseudonym — resolved from the bearer token by the handler.
func MeView(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week, code string) (Me, error) {
	weeks := weeksBack(week, 8)
	rows, err := f.PersonWeeks(ctx, code, weeks[0], week)
	if err != nil {
		return Me{}, err
	}
	byWeek := map[domain.Week]domain.PersonWeek{}
	for _, r := range rows {
		byWeek[r.Week] = r
	}
	history := make([]domain.PersonWeek, 0, len(weeks))
	for _, w := range weeks {
		history = append(history, byWeek[w])
	}
	cur := byWeek[week]

	v := Me{
		Code:      shortCode(code),
		WeekLabel: weekNumber(week),
		Stored:    CopyMeStored,
		Remove:    CopyMeRemove,
	}
	v.Metrics = meMetrics(cur, history)
	v.Trends = meTrends(ctx, f, s, code, weeks, history)

	sug, err := suggestionFor(ctx, f, s, code, week)
	if err == nil && sug != "" {
		v.Suggestion = &Suggestion{Text: HTML(sug)}
	}
	return v, nil
}

// meMetrics renders the eight personal numbers beside the person's own 8-week median. Volume
// stays beside every rate (the same rule as the fleet tiles).
func meMetrics(cur domain.PersonWeek, history []domain.PersonWeek) []MeMetric {
	med := func(f func(domain.PersonWeek) float64) float64 {
		vals := make([]float64, 0, len(history))
		for _, h := range history {
			vals = append(vals, f(h))
		}
		return median(vals)
	}
	mk := func(key, icon, color, soft, label, value, note string) MeMetric {
		return MeMetric{Key: key, Icon: icon, Color: color, Soft: soft, Label: label, Value: value, Note: note}
	}
	out := []MeMetric{
		mk(KeySessions, "i-activity", "var(--series-2)", "var(--series-2-soft)", "sessions",
			comma(int64(cur.Sessions)), fmt.Sprintf("own median %s", comma(int64(med(func(p domain.PersonWeek) float64 { return float64(p.Sessions) }))))),
	}
	spendNote := fmt.Sprintf("own median %s", money(med(func(p domain.PersonWeek) float64 { return p.CostUSD })))
	if cur.CostEstimatedUSD > 0 {
		spendNote += " · partly estimated"
	}
	if cur.CostUSD == 0 && cur.Turns > 0 {
		spendNote = CopyUnpriced + " · " + spendNote
	}
	out = append(out, mk(KeySpend, "i-dollar", "var(--series-3)", "var(--series-3-soft)", "spend",
		money(cur.CostUSD), spendNote))
	out = append(out,
		mk(KeyCommits, "i-commit", "var(--series-4)", "var(--series-4-soft)", "commits",
			comma(int64(cur.Commits)), fmt.Sprintf("own median %s", comma(int64(med(func(p domain.PersonWeek) float64 { return float64(p.Commits) }))))),
		mk(KeyPRs, "i-pr", "var(--series-5)", "var(--series-5-soft)", "PRs",
			comma(int64(cur.PRs)), fmt.Sprintf("own median %s", comma(int64(med(func(p domain.PersonWeek) float64 { return float64(p.PRs) }))))),
	)
	failed := "—"
	if cur.ToolCalls > 0 {
		failed = oneDec(prevRate(cur.FailedCalls, cur.ToolCalls))
	}
	out = append(out, mk(KeyFailed, "i-alert", "var(--series-7)", "var(--series-7-soft)", "failed calls / 100",
		failed, fmt.Sprintf("own median %s · %s tool calls",
			oneDec(med(func(p domain.PersonWeek) float64 {
				if p.ToolCalls == 0 {
					return 0
				}
				return 100 * float64(p.FailedCalls) / float64(p.ToolCalls)
			})), comma(int64(cur.ToolCalls)))))
	// Compactions and starting tokens are per session, so a busy week does not read as a worse
	// one; the median is over the weeks that had sessions. Retry loops stay a count: one person
	// has about one a week, and "0.08 per session" says less than "1 in 12 sessions".
	perSession := func(v float64, p domain.PersonWeek) (float64, bool) {
		if p.Sessions == 0 {
			return 0, false
		}
		return v / float64(p.Sessions), true
	}
	ownMedian := func(f func(domain.PersonWeek) float64) float64 {
		vals := make([]float64, 0, len(history))
		for _, h := range history {
			if v, ok := perSession(f(h), h); ok {
				vals = append(vals, v)
			}
		}
		return median(vals)
	}
	compOf := func(p domain.PersonWeek) float64 { return float64(p.Compactions) }
	startOf := func(p domain.PersonWeek) float64 { return float64(p.ContextStartTokens) }
	comp, start := "—", "—"
	if v, ok := perSession(compOf(cur), cur); ok {
		comp = oneDec(v)
	}
	if v, ok := perSession(startOf(cur), cur); ok {
		start = fmt.Sprintf("%sk", comma(int64(math.Round(v/1000))))
	}
	out = append(out,
		mk(KeyLoops, "i-repeat", "var(--series-8)", "var(--series-8-soft)", "retry loops",
			comma(int64(cur.Loops)), fmt.Sprintf("own median %s · in %s sessions",
				comma(int64(med(func(p domain.PersonWeek) float64 { return float64(p.Loops) }))), comma(int64(cur.Sessions)))),
		mk(KeyCompacts, "i-database", "var(--series-8)", "var(--series-8-soft)", "compactions / session",
			comp, fmt.Sprintf("own median %s · %s sessions", oneDec(ownMedian(compOf)), comma(int64(cur.Sessions)))),
		mk(KeyContextAt, "i-clock", "var(--series-6)", "var(--series-6-soft)", "tokens at session start",
			start, fmt.Sprintf("own median %sk · %s sessions", comma(int64(math.Round(ownMedian(startOf)/1000))), comma(int64(cur.Sessions)))),
	)
	// The structured facts behind each tile: the volume every rate was computed from.
	for i := range out {
		switch out[i].Key {
		case KeySessions:
			out[i].Unit, out[i].Volume, out[i].VolumeLabel = UnitCount, float64(cur.Turns), "turns"
		case KeySpend:
			out[i].Unit, out[i].Volume, out[i].VolumeLabel = UnitUSD, float64(cur.Turns), "turns"
		case KeyCommits, KeyPRs, KeyLoops:
			out[i].Unit, out[i].Volume, out[i].VolumeLabel = UnitCount, float64(cur.Sessions), "sessions"
		case KeyCompacts, KeyContextAt:
			out[i].Unit, out[i].Volume, out[i].VolumeLabel = UnitPerSession, float64(cur.Sessions), "sessions"
			out[i].Rate, out[i].NotObserved = true, cur.Sessions == 0
		case KeyFailed:
			out[i].Unit, out[i].Volume, out[i].VolumeLabel = UnitPer100, float64(cur.ToolCalls), "tool calls"
			out[i].Rate, out[i].NotObserved = true, cur.ToolCalls == 0
		}
	}
	return out
}

// suggestionFor picks at most one artifact this person has never used, from what the fleet has
// shown: at least SuggestionMinPeople people use it this week, and either people in the person's
// own area use it or it is the organization's own. One suggestion at a time; no catalog, no score.
//
// Popularity across the whole organization is not enough. On the invented Acme fleet it told
// Platform engineers "28 people here use sentry", a server only Payments and Mobile have set up,
// and it pushed deploy-check, the tool their own area had taken up, out of the one slot.
// Instructions files are left out because a repository loads them, not a person; Claude Code's
// own commands and subagents because Claude Code starts them or they are always there. When
// nothing fits, the page suggests nothing.
func suggestionFor(ctx context.Context, f Fetcher, s SettingsReader, code string, week domain.Week) (string, error) {
	reach, err := f.Reach(ctx, week)
	if err != nil {
		return "", err
	}
	fr := floor(ctx, s)
	if fr < SuggestionMinPeople {
		fr = SuggestionMinPeople
	}
	candidates := make([]domain.ArtifactWeek, 0, len(reach))
	for _, r := range reach {
		if r.People >= fr {
			candidates = append(candidates, r)
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].People > candidates[j].People })
	for _, c := range candidates {
		if c.Kind == "instructions" || c.IsBuiltin {
			continue
		}
		firsts, err := f.FirstUses(ctx, c.Artifact, c.Kind)
		if err != nil {
			continue
		}
		if _, tried := firsts[code]; tried {
			continue
		}
		// Said in the person's own area when enough of its people use it there.
		if n, area := areaUsers(ctx, f, code, week, c, fr); n > 0 {
			return fmt.Sprintf("<b>%d people in your area (%s) use %s.</b> You have not tried it yet.", n, esc(area), esc(nameForSuggestion(c))), nil
		}
		if c.IsOrg {
			return fmt.Sprintf("<b>%d people here use %s, one of the organization's own.</b> You have not tried it yet.", c.People, esc(nameForSuggestion(c))), nil
		}
	}
	return "", nil
}

// PersonAreaReader reads the area one enrollment is labeled with.
type PersonAreaReader interface {
	PersonArea(ctx context.Context, code string) (string, error)
}

// areaUsers is how many people in code's area used c in the week, when that reaches fl; 0 when
// the store has no areas, the person has none, or fewer than fl people in it use c.
func areaUsers(ctx context.Context, f Fetcher, code string, week domain.Week, c domain.ArtifactWeek, fl int) (int, string) {
	pr, ok1 := f.(PersonAreaReader)
	ar, ok2 := f.(AreaFactsReader)
	if !ok1 || !ok2 {
		return 0, ""
	}
	area, err := pr.PersonArea(ctx, code)
	if err != nil || area == "" {
		return 0, ""
	}
	rows, err := ar.AreaAdoption(ctx, week, c.Artifact, c.Kind)
	if err != nil {
		return 0, ""
	}
	for _, r := range rows {
		if r.Team == area && r.Using >= fl && r.Active >= fl {
			return r.Using, area
		}
	}
	return 0, ""
}

func nameForSuggestion(c domain.ArtifactWeek) string {
	if strings.HasPrefix(c.Artifact, "/") {
		return c.Artifact
	}
	return c.Artifact
}

// shortCode renders a pseudonym as a short code ("p-7f3a"). The full hash never
// appears on a screen.
func shortCode(code string) string {
	c := strings.ToLower(strings.TrimSpace(code))
	if len(c) > 4 {
		c = c[:4]
	}
	return "p-" + c
}

// ---- Settings -----------------------------------------------------------------------------

// SettingsInputs are the raw facts the handler gathers; SettingsView formats them. No secret
// value ever enters this struct — secrets arrive as set/unset booleans.
type SettingsInputs struct {
	ServerURL string
	PublicURL string
	ServerID  string
	AdminSet  bool
	AdminURL  string
	Design    string // classic | studio, canonical (see DesignOf)

	Roster     []RosterRow
	Enrolled   int
	Active     int
	Unassigned int
	Floor      int
	Retention  int

	OrgPatterns string
	ThirdParty  string
	Rollouts    []RolloutRow

	PricingSource string
	PricingAt     int64
	PricingRows   int
	PricingStale  bool

	GitProvider  string
	GitTokenSet  bool
	GitRepos     string
	CommitSource string
	GitAt        int64

	Invites []domain.EnrollInvite

	RotatedLink  string // the one-time rotated admin token line
	MintedInvite string // the one-time invite link
	ExportPath   string
}

// SettingsView formats the Settings screen. The roster becomes team totals: nothing on the
// screen lists a person, their code or when they were last seen, and an invite shows its state,
// never who used it.
func SettingsView(ctx context.Context, clk port.Clock, in SettingsInputs) Settings {
	now := clk.Now().Unix()
	v := Settings{
		ServerURL: in.ServerURL, PublicURL: in.PublicURL, ServerID: in.ServerID,
		PlainHTTP: in.ServerURL != "" && enroll.CheckServerURL(in.ServerURL) != nil,
		AdminSet:  in.AdminSet, AdminURL: in.AdminURL,
		Design: in.Design,
		Floor:  in.Floor, Retention: in.Retention,
		OrgPatterns: in.OrgPatterns,
		ThirdParty:  in.ThirdParty, ThirdDflt: DefaultThirdParty,
		PricingSource: in.PricingSource, PricingStale: in.PricingStale,
		GitProvider: in.GitProvider, GitTokenSet: in.GitTokenSet, GitRepos: in.GitRepos,
		CommitSource: in.CommitSource,
		AdminRotated: in.RotatedLink,
		MintedInvite: in.MintedInvite, ExportPath: in.ExportPath,
		Rollouts: in.Rollouts, Goals: GoalChoices,
	}
	v.Teams = TeamTotals(in.Roster)
	v.TeamCounts = HTML(fmt.Sprintf("%d enrolled · %d active · %d unassigned · floor %d",
		in.Enrolled, in.Active, in.Unassigned, in.Floor))

	v.PricingSync = fmt.Sprintf("%s · %d models", agoOrNever(now, in.PricingAt), in.PricingRows)
	if in.PricingStale {
		v.PricingSync += " · stale"
	}
	v.GitSync = agoOrNever(now, in.GitAt)

	for _, inv := range in.Invites {
		state := "active"
		switch {
		case inv.RevokedAt > 0:
			state = "revoked"
		case inv.UsedAt > 0:
			state = "used"
		case inv.ExpiresAt > 0 && inv.ExpiresAt <= now:
			state = "expired"
		}
		expires := "never"
		if inv.ExpiresAt > 0 {
			expires = time.Unix(inv.ExpiresAt, 0).UTC().Format("2 Jan 15:04")
		}
		label := inv.Label
		if label == "" {
			label = "—" // a used invite forgets its label
		}
		v.Invites = append(v.Invites, InviteRow{
			ID: inv.ID, Label: label,
			Created: time.Unix(inv.CreatedAt, 0).UTC().Format("2 Jan 15:04"),
			Expires: expires, State: state,
			Revocable: state == "active",
		})
	}
	return v
}

func agoOrNever(now, at int64) string {
	if at <= 0 {
		return CopyNotObserved
	}
	return ago(now-at) + " · " + timeOfDay(at)
}

// Week formatting shared with the HTTP chrome. The screens and the shell must never disagree
// about what week is on the glass.
func WeekNumber(w domain.Week) string           { return weekNumber(w) }
func WeekTag(w domain.Week) string              { return weekTag(w) }
func WeekDates(w domain.Week, long bool) string { return weekDates(w, long) }

// WeekShift moves a week label n weeks on the Monday axis.
func WeekShift(w domain.Week, n int) (domain.Week, error) { return rollup.AddWeeks(w, n) }

// CurrentWeek is the ISO week label a moment belongs to (rollup.WeekOf).
func CurrentWeek(now time.Time) domain.Week { return rollup.WeekOf(now) }

// ---- rollup helpers used by both screens --------------------------------------------------

// TeamTotal is one team label and how many enrolled people carry it. It is all the admin sees of
// the roster.
type TeamTotal struct {
	Team   string // "" for the people no team label reached
	People int
}

// TeamTotals counts the roster by team, teams in name order and the unlabelled last.
func TeamTotals(roster []RosterRow) []TeamTotal {
	counts := map[string]int{}
	for _, r := range roster {
		counts[strings.TrimSpace(r.Team)]++
	}
	out := make([]TeamTotal, 0, len(counts))
	for team, n := range counts {
		out = append(out, TeamTotal{Team: team, People: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Team == "") != (out[j].Team == "") {
			return out[j].Team == ""
		}
		return out[i].Team < out[j].Team
	})
	return out
}
