// Package adoption answers "is the team picking this up?" for skills, commands, plugins and
// other artifacts: installed → loaded → used in 2+ sessions, four-week retention, new adopters per
// week and rollout progress against the enrolled roster. It is the one app-level entry point the
// screens and any other caller (an MCP tool, an export) share; the floor is applied here through
// internal/app/rollup, so no caller can get a below-floor home-grown name.
package adoption

import (
	"context"
	"sort"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// Reader is the read side Adoption needs. The SQLite store satisfies it.
type Reader interface {
	AdoptionWeeks(ctx context.Context, from, to domain.Week) ([]domain.AdoptionStage, error)
	NewAdopters(ctx context.Context, from, to domain.Week) ([]domain.NewAdopters, error)
	RolloutReach(ctx context.Context, to domain.Week) ([]domain.RolloutReach, error)
	KindFunnel(ctx context.Context, kind string, week domain.Week) (domain.KindFunnel, error)
}

// Artifact is one named artifact's funnel in the selected week. Every rate a screen derives from
// it has its volume here: Loaded of Installed, Repeat of Loaded, Retained of Cohort.
type Artifact struct {
	Name      string      `json:"name"`
	Kind      string      `json:"kind"`
	Scope     string      `json:"scope"` // "org" | "builtin" | "home" | "other"
	Installed int         `json:"installed_people"`
	Loaded    int         `json:"loaded_people"`
	Repeat    int         `json:"used_2plus_sessions_people"`
	Sessions  int         `json:"sessions"`
	Uses      int         `json:"uses"`
	Cohort    int         `json:"retention_cohort_people"`
	Retained  int         `json:"retained_people"`
	FirstWeek domain.Week `json:"first_week,omitempty"`
	New       int         `json:"new_adopters_this_week"`
	Folded    int         `json:"folded_names,omitempty"` // on 'other' only
}

// Unused is the installed people who did not load it in the week (never negative).
func (a Artifact) Unused() int { return max(a.Installed-a.Loaded, 0) }

// WeekAdopters is one week of first loads: per named artifact and 'other'.
type WeekAdopters struct {
	Week   domain.Week    `json:"week"`
	ByName map[string]int `json:"by_name"`
	Total  int            `json:"total"`
}

// Rollout is one rollout row's progress: people who have loaded it of the people enrolled.
type Rollout struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Arrived  string `json:"arrived_at"`
	Mode     string `json:"mode"`
	People   int    `json:"people"`
	Enrolled int    `json:"enrolled"`
}

// Report is the week's adoption picture with the floor applied.
type Report struct {
	Week      domain.Week    `json:"week"`
	Weeks     []domain.Week  `json:"weeks"`
	Floor     int            `json:"floor"`
	Artifacts []Artifact     `json:"artifacts"`       // named rows, loaded people descending
	Other     *Artifact      `json:"other,omitempty"` // the folded aggregate, when anything folded
	Spread    []WeekAdopters `json:"spread"`          // one entry per week in Weeks
	Rollouts  []Rollout      `json:"rollouts"`
	Funnel    Funnel         `json:"funnel"` // the kind's funnel in distinct people (skills by default)
}

// Funnel is one kind's week in distinct people: installed → loaded → used in 2+ sessions → came
// back after loading one in the four weeks before. Each step is a count of the step before.
type Funnel struct {
	Kind      string `json:"kind"`
	Installed int    `json:"installed_people"`
	Loaded    int    `json:"loaded_people"`
	Repeat    int    `json:"used_2plus_sessions_people"`
	Returning int    `json:"returning_people"`
}

// Options narrow a report. Weeks is the spread window (default 12); Kind keeps one artifact kind
// ("skill", "command", …; empty keeps all); Enrolled is the rollout denominator.
type Options struct {
	Weeks    int
	Kind     string
	Enrolled int
}

// Adoption builds the week's report: the funnel per artifact (floor applied), new adopters per
// week over the window, and rollout progress.
func Adoption(ctx context.Context, r Reader, floor int, week domain.Week, opt Options) (Report, error) {
	if opt.Weeks <= 0 {
		opt.Weeks = 12
	}
	rep := Report{Week: week, Floor: floor}
	from, err := rollup.AddWeeks(week, -opt.Weeks+1)
	if err != nil {
		return rep, err
	}
	for w := from; ; {
		rep.Weeks = append(rep.Weeks, w)
		if w == week || len(rep.Weeks) > 52 {
			break
		}
		if w, err = rollup.AddWeeks(w, 1); err != nil {
			return rep, err
		}
	}

	stages, err := r.AdoptionWeeks(ctx, week, week)
	if err != nil {
		return rep, err
	}
	rolls, err := r.RolloutReach(ctx, week)
	if err != nil {
		return rep, err
	}
	stages = ofKind(InstalledByRollout(stages, rolls, opt.Enrolled), opt.Kind)
	named, other, folded := rollup.Adoption(stages, floor)

	adopters, err := r.NewAdopters(ctx, from, week)
	if err != nil {
		return rep, err
	}
	// The spread window folds by the window's own funnel, so a name that reached the floor in an
	// earlier week keeps its weeks even when it is quiet now.
	span, err := r.AdoptionWeeks(ctx, from, week)
	if err != nil {
		return rep, err
	}
	spanNamed, _, _ := rollup.Adoption(ofKind(span, opt.Kind), floor)
	keepKind := map[string]bool{}
	for _, s := range span {
		if opt.Kind == "" || s.Kind == opt.Kind {
			keepKind[s.Kind+"\x00"+s.Artifact] = true
		}
	}
	var kept []domain.NewAdopters
	for _, a := range adopters {
		if keepKind[a.Kind+"\x00"+a.Artifact] {
			kept = append(kept, a)
		}
	}
	floored := rollup.NewAdopters(kept, spanNamed)
	byWeek := map[domain.Week]*WeekAdopters{}
	for _, w := range rep.Weeks {
		rep.Spread = append(rep.Spread, WeekAdopters{Week: w, ByName: map[string]int{}})
	}
	for i := range rep.Spread {
		byWeek[rep.Spread[i].Week] = &rep.Spread[i]
	}
	newThisWeek := map[string]int{}
	for _, a := range floored {
		wa := byWeek[a.Week]
		if wa == nil {
			continue
		}
		wa.ByName[a.Artifact] += a.Adopters
		wa.Total += a.Adopters
		if a.Week == week {
			newThisWeek[a.Kind+"\x00"+a.Artifact] = a.Adopters
		}
	}

	for _, s := range named {
		rep.Artifacts = append(rep.Artifacts, Artifact{
			Name: s.Artifact, Kind: s.Kind, Scope: rollup.AdoptionScope(s),
			Installed: s.Installed, Loaded: s.Loaded, Repeat: s.Repeat, Sessions: s.Sessions, Uses: s.Uses,
			Cohort: s.Cohort, Retained: s.Retained, FirstWeek: s.FirstWeek,
			New: newThisWeek[s.Kind+"\x00"+s.Artifact],
		})
	}
	if folded > 0 {
		rep.Other = &Artifact{Name: rollup.ScopeOther, Scope: rollup.ScopeOther,
			Installed: other.Installed, Loaded: other.Loaded, Repeat: other.Repeat,
			Sessions: other.Sessions, Uses: other.Uses, Cohort: other.Cohort, Retained: other.Retained,
			Folded: folded}
	}

	fk := opt.Kind
	if fk == "" {
		fk = "skill"
	}
	kf, err := r.KindFunnel(ctx, fk, week)
	if err != nil {
		return rep, err
	}
	rep.Funnel = Funnel{Kind: fk, Installed: kf.Installed, Loaded: kf.Loaded, Repeat: kf.Repeat, Returning: kf.Returning}

	for _, x := range rolls {
		if opt.Kind != "" && x.Kind != opt.Kind {
			continue
		}
		rep.Rollouts = append(rep.Rollouts, Rollout{Name: x.Artifact, Kind: x.Kind, Arrived: x.ArrivedAt,
			Mode: x.Mode, People: x.People, Enrolled: opt.Enrolled})
	}
	return rep, nil
}

func ofKind(rows []domain.AdoptionStage, kind string) []domain.AdoptionStage {
	if kind == "" {
		return rows
	}
	out := rows[:0:0]
	for _, r := range rows {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out
}

// TopSpreading returns the named artifacts with the most new adopters across the window, most
// first, at most n — the series a spread chart stacks.
func (r Report) TopSpreading(n int) []string {
	tot := map[string]int{}
	for _, w := range r.Spread {
		for name, c := range w.ByName {
			if name != rollup.ScopeOther {
				tot[name] += c
			}
		}
	}
	names := make([]string, 0, len(tot))
	for k := range tot {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool {
		if tot[names[i]] != tot[names[j]] {
			return tot[names[i]] > tot[names[j]]
		}
		return names[i] < names[j]
	})
	if len(names) > n {
		names = names[:n]
	}
	return names
}

// InstalledByRollout fills "installed" for MCP servers. Claude Code reports the skills and
// plugins in a session's context, never its MCP servers, so nothing records who has a server.
// A server on the rollout list with mode org was installed for everyone enrolled: its installed
// figure is the roster, and a server nobody called still gets its row. Other kinds are unchanged.
func InstalledByRollout(stages []domain.AdoptionStage, rolls []domain.RolloutReach, enrolled int) []domain.AdoptionStage {
	if enrolled <= 0 {
		return stages
	}
	out := append([]domain.AdoptionStage{}, stages...)
	for _, x := range rolls {
		if x.Kind != "mcp" || x.Mode != "org" {
			continue
		}
		found := false
		for i := range out {
			if out[i].Kind == "mcp" && out[i].Artifact == x.Artifact {
				out[i].Installed = max(out[i].Installed, enrolled)
				out[i].IsOrg = true
				found = true
			}
		}
		if !found {
			out = append(out, domain.AdoptionStage{Artifact: x.Artifact, Kind: "mcp", IsOrg: true, Installed: enrolled})
		}
	}
	return out
}
