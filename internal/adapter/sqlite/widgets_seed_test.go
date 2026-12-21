// TestWidgetsSeed builds a small, realistic database for the Overview widgets and the adoption
// columns: 40 synthetic people over 14 weeks, skills that spread, a rollout, installed-but-unused
// skills, attributed spend, hooks, permission waits and delivery rows. Gated on an environment
// variable so the normal test run never writes anywhere:
//
//	CARDO_FLASH_WIDGET_DB=/path/to/data-dir/cardo-flash.db \
//	go test ./internal/adapter/sqlite -run TestWidgetsSeed -count=1
//
// Every name is made up; no row comes from a real person.

package sqlite

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/ui"
)

func TestWidgetsSeed(t *testing.T) {
	path := os.Getenv("CARDO_FLASH_WIDGET_DB")
	if path == "" {
		t.Skip("set CARDO_FLASH_WIDGET_DB to seed the widget database")
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	seedWidgets(t, s, time.Now().UTC())
	if err := s.RebuildWeeks(ctx, spanWeeks(t, s)); err != nil {
		t.Fatal(err)
	}
}

// widgetSkill is one artifact of the synthetic team: who has it installed and who uses it, by
// week index (0 = oldest).
type widgetSkill struct {
	kind, name, fileKind string
	org                  bool
	start                int     // first week anyone uses it
	installed            float64 // share of people who have it in context (skills only)
	reach                float64 // share of people using it once it has fully spread
	spreadWeeks          int     // weeks from start to full reach
}

func seedWidgets(t *testing.T, s *Store, now time.Time) {
	t.Helper()
	ctx := context.Background()
	const people, weeks = 40, 14
	rng := rand.New(rand.NewSource(7))
	skills := []widgetSkill{
		{"skill", "release-notes", "org", true, 8, 1.0, 0.55, 4},
		{"command", "/review", "org", true, 3, 0, 0.7, 5},
		{"skill", "tdd", "user", false, 1, 0.6, 0.45, 9},
		{"skill", "deploy-check", "project", false, 0, 0.3, 0.18, 2},
		{"skill", "sql-style", "user", false, 2, 0.65, 0.08, 3},
		{"skill", "flaky-hunter", "user", false, 5, 0.1, 0.06, 2},
		{"command", "/init", "builtin", false, 0, 0, 0.2, 1},
		{"subagent", "Explore", "builtin", false, 0, 0, 0.5, 4},
		{"subagent", "code-reviewer", "project", false, 6, 0, 0.25, 4},
		{"mcp", "github", "user", false, 0, 0, 0.35, 3},
	}
	models := []struct {
		name string
		cost float64
		from int
	}{{"claude-sonnet-4-5", 0.045, 0}, {"claude-opus-4-1", 0.16, 0}, {"claude-haiku-4-5", 0.008, 4}, {"claude-opus-4-5", 0.11, 9}}
	tools := []struct {
		name string
		fail float64
	}{{"Bash", 0.09}, {"Read", 0.01}, {"Edit", 0.04}, {"Grep", 0.02}, {"Write", 0.03}, {"WebFetch", 0.14}, {"mcp__github__create_pr", 0.11}}
	hookSources := []string{"settings", "prettier-format", "security-guard"}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	mon := now.Truncate(24*time.Hour).AddDate(0, 0, -((int(now.Weekday()) + 6) % 7))
	first := mon.AddDate(0, 0, -7*(weeks-1))
	for p := 0; p < people; p++ {
		team := []string{"platform", "payments", "mobile", "data"}[p%4]
		exec(`INSERT INTO enrollments (pseudonym, server_id, team, enrolled_at, last_seen_at, status) VALUES (?, 'srv-demo', ?, ?, ?, 'active')`,
			fmt.Sprintf("demo-p%02d", p), team, first.Unix()-86400*int64(p%5), now.Unix())
	}
	sid, tid := 0, 0
	for w := 0; w < weeks; w++ {
		monday := first.AddDate(0, 0, 7*w)
		for p := 0; p < people; p++ {
			// A few people join late and one goes quiet: the roster is never flat.
			if (p >= 34 && w < 5) || (p == 7 && w > 10) {
				continue
			}
			pseudo := fmt.Sprintf("demo-p%02d", p)
			nsess := 3 + rng.Intn(6) + w/4
			for k := 0; k < nsess; k++ {
				sid++
				day := rng.Intn(5)
				if rng.Float64() < 0.08 {
					day = 5 + rng.Intn(2)
				}
				hour := 8 + int(rng.NormFloat64()*2.2+5)
				if hour < 0 || hour > 23 {
					hour = 13
				}
				start := monday.Add(time.Duration(day)*24*time.Hour + time.Duration(hour)*time.Hour + time.Duration(rng.Intn(3600))*time.Second)
				if start.After(now) {
					continue
				}
				session := fmt.Sprintf("demo-s%05d", sid)
				commits := 0
				if rng.Float64() < 0.55 {
					commits = 1 + rng.Intn(3)
				}
				prs := 0
				if rng.Float64() < 0.2 {
					prs = 1
				}
				exec(`INSERT INTO sessions (session_id, pseudonym, started_at, ended_at, app_version, actor_kind, source, commits_count, prs_count) VALUES (?, ?, ?, ?, '2.1.320', 'person', 'otel', ?, ?)`,
					session, pseudo, start.Unix(), start.Unix()+int64(1200+rng.Intn(5400)), commits, prs)
				repos := []string{"github.com/acme/api", "github.com/acme/web", "github.com/acme/mobile", "github.com/acme/infra"}
				for c := 0; c < commits; c++ {
					exec(`INSERT INTO commits (sha, repo, pseudonym, authored_at, session_id, claude_assisted, source) VALUES (?, ?, ?, ?, ?, ?, 'git')`,
						fmt.Sprintf("%s-c%d", session, c), repos[(p+c)%len(repos)], pseudo, start.Unix()+int64(600*(c+1)), session, btoi(rng.Float64() < 0.7))
				}
				exec(`INSERT INTO session_events (session_id, ts, kind, label, value) VALUES (?, ?, 'surface', ?, 1)`,
					session, start.Unix(), []string{"cli", "cli", "vscode", "jetbrains"}[rng.Intn(4)])
				// The artifacts this session has in context and the ones it uses.
				var used []widgetSkill
				for i, sk := range skills {
					hasIt := sk.installed > 0 && float64((p*7+i*3)%people)/people < sk.installed && w >= sk.start
					if sk.org && sk.kind == "skill" && w >= sk.start {
						hasIt = true
					}
					if hasIt {
						exec(`INSERT OR IGNORE INTO artifact_available (session_id, ts, kind, name) VALUES (?, ?, ?, ?)`, session, start.Unix(), sk.kind, sk.name)
					}
					if w < sk.start {
						continue
					}
					frac := sk.reach
					if sk.spreadWeeks > 0 && w-sk.start < sk.spreadWeeks {
						frac = sk.reach * float64(w-sk.start+1) / float64(sk.spreadWeeks+1)
					}
					user := float64((p*13+i*5)%people)/people < frac
					if sk.installed > 0 && sk.kind == "skill" && !sk.org && !hasIt {
						user = false
					}
					if user && rng.Float64() < 0.6 {
						used = append(used, sk)
						isOrg := 0
						if sk.org {
							isOrg = 1
						}
						exec(`INSERT INTO artifact_loads (session_id, ts, kind, name, file_kind, load_reason, is_org) VALUES (?, ?, ?, ?, ?, 'invoked', ?)`,
							session, start.Unix()+60, sk.kind, sk.name, sk.fileKind, isOrg)
					}
				}
				// Turns: model mix shifts over the weeks; a long context costs more.
				nturns := 5 + rng.Intn(18)
				ctxTokens := 20000 + rng.Intn(30000)
				for k2 := 0; k2 < nturns; k2++ {
					tid++
					m := models[rng.Intn(2)]
					if w >= 4 && rng.Float64() < 0.25 {
						m = models[2]
					}
					if w >= 9 && rng.Float64() < 0.35 {
						m = models[3]
					}
					ctxTokens += 8000 + rng.Intn(25000)
					cacheRead := int(float64(ctxTokens) * (0.55 + 0.03*float64(w)))
					if cacheRead > ctxTokens {
						cacheRead = ctxTokens
					}
					cost := m.cost * (1 + float64(ctxTokens)/200000)
					ts := start.Unix() + int64(k2*90)
					prompt := fmt.Sprintf("%s-p%d", session, k2/3+1)
					exec(`INSERT INTO turns (session_id, ts, prompt_id, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd, cost_estimated, unpriced, duration_ms) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?)`,
						session, ts, prompt, m.name, ctxTokens-cacheRead, 400+rng.Intn(2500), cacheRead, 2000+rng.Intn(6000), cost, 4000+rng.Intn(40000))
					if len(used) > 0 && rng.Float64() < 0.4 {
						sk := used[rng.Intn(len(used))]
						kind := sk.kind
						if kind == "command" {
							kind = "skill"
						}
						exec(`INSERT OR IGNORE INTO artifact_costs (session_id, ts, prompt_id, model, kind, name, cost_usd, estimated) VALUES (?, ?, ?, ?, ?, ?, ?, 0)`,
							session, ts, prompt, m.name, kind, sk.name, cost)
					}
					for c := 0; c < 1+rng.Intn(3); c++ {
						tl := tools[rng.Intn(len(tools))]
						ok := 1
						if rng.Float64() < tl.fail*(1.2-0.04*float64(w)) {
							ok = 0
						}
						wait := 0
						if rng.Float64() < 0.12 {
							wait = 800 + rng.Intn(14000)
						}
						exec(`INSERT INTO tool_calls (session_id, ts, tool_use_id, tool_name, succeeded, duration_ms, is_edit, denied, permission_wait_ms) VALUES (?, ?, ?, ?, ?, ?, 0, 0, ?)`,
							session, ts+int64(c*5), fmt.Sprintf("demo-u%d-%d", tid, c), tl.name, ok, 100+rng.Intn(4000), wait)
						if wait > 0 {
							decision := "allow"
							if rng.Float64() < 0.1 {
								decision = "deny"
							}
							exec(`INSERT INTO policy_events (session_id, ts, tool_name, decision, source, wait_ms) VALUES (?, ?, ?, ?, 'user', ?)`, session, ts+int64(c*5), tl.name, decision, wait)
						}
					}
				}
				if ctxTokens > 300000 {
					exec(`INSERT INTO context_events (session_id, ts, kind, tokens_before, tokens_after, cache_read_tokens, cache_write_tokens, cost_usd) VALUES (?, ?, 'compaction', ?, 40000, 0, 0, 0.05)`,
						session, start.Unix()+int64(nturns*90), ctxTokens)
				}
				for h := 0; h < 2+rng.Intn(4); h++ {
					src := hookSources[rng.Intn(len(hookSources))]
					exec(`INSERT INTO hook_runs (session_id, ts, event, source, duration_ms, timed_out, context_chars) VALUES (?, ?, 'PreToolUse', ?, ?, ?, ?)`,
						session, start.Unix()+int64(h*30), src, 40+rng.Intn(900), btoi(rng.Float64() < 0.01), rng.Intn(400))
				}
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for _, r := range []ui.RolloutRow{
		{Artifact: "release-notes", Kind: "skill", Arrived: first.AddDate(0, 0, 7*8).Format("2006-01-02"), Mode: "org", Note: "release flow"},
		{Artifact: "/review", Kind: "command", Arrived: first.AddDate(0, 0, 7*3).Format("2006-01-02"), Mode: "org", Note: "review flow"},
	} {
		if err := s.PutRollout(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
