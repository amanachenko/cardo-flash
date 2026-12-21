package sqlite

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// spanWeeks enumerates every week between the raw span's first and last event.
func spanWeeks(t *testing.T, s *Store) []domain.Week {
	t.Helper()
	first, last, err := s.RawSpan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	lo, hi := rollup.WeekOf(time.Unix(first, 0)), rollup.WeekOf(time.Unix(last, 0))
	out := []domain.Week{lo}
	for w := lo; w != hi; {
		nw, err := rollup.AddWeeks(w, 1)
		if err != nil {
			t.Fatal(err)
		}
		w = nw
		out = append(out, w)
	}
	return out
}

// TestZZRebuildProfile times each rebuild phase against a 1M-row seed.
func TestZZRebuildProfile(t *testing.T) {
	dbPath := t.TempDir() + "/prof.db"
	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	benchSeed(t, s, 1_000_000)

	ranges, err := weekRanges(spanWeeks(t, s))
	if err != nil {
		t.Fatal(err)
	}
	labels := make([]any, len(ranges))
	for i, r := range ranges {
		labels[i] = r.week
	}

	phase := func(name string, f func() error) {
		start := time.Now()
		if err := f(); err != nil {
			t.Fatal(err)
		}
		fmt.Printf("PHASE %-24s %v\n", name, time.Since(start).Round(time.Millisecond))
	}

	// Two passes: cold then warm (the 10-minute tick rebuilds a warm DB).
	for pass := 1; pass <= 2; pass++ {
		fmt.Printf("=== pass %d ===\n", pass)
		phase("delete rollups", func() error {
			for _, table := range []string{
				"person_week", "artifact_person_week", "artifact_week", "team_week",
			} {
				if _, err := s.db.ExecContext(ctx,
					`DELETE FROM `+table+` WHERE week IN (`+placeholders(len(labels))+`)`,
					labels...); err != nil {
					return err
				}
			}
			return nil
		})
		phase("temp tables", func() error {
			for _, ddl := range []string{wkSessionsDDL, sessStatsDDL, sessSumsDDL, sessLoopsDDL, apSessDDL} {
				if _, err := s.db.ExecContext(ctx, ddl); err != nil {
					return err
				}
			}
			return nil
		})
		if pass == 1 {
			for _, ins := range []rebuildStmt{
				{"artifact_person_week", insertArtifactPersonWeek, false, 0},
				{"artifact_week", insertArtifactWeek, false, 2},
			} {
				rows, err := s.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+renderSQL(ins, ranges),
					insArgs(ins, ranges, labels)...)
				if err != nil {
					t.Fatal(err)
				}
				fmt.Println("--- plan", ins.name)
				for rows.Next() {
					var id, parent, notused int
					var detail string
					if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
						t.Fatal(err)
					}
					fmt.Println("   ", detail)
				}
				rows.Close()
			}
		}
		phase("wk_sessions", func() error {
			wk := rebuildStmt{"wk_sessions", wkSessionsFill, true, 0}
			_, err := s.db.ExecContext(ctx, renderSQL(wk, ranges), insArgs(wk, ranges, labels)...)
			return err
		})
		phase("fillSessLoops", func() error { return fillSessLoops(ctx, s.db) })
		phase("fillSessStats", func() error { return fillSessStats(ctx, s.db) })
		for _, ins := range []rebuildStmt{
			{"updateSessStart", updateSessStart, false, 0},
			{"person_week", insertPersonWeek, false, 0},
			{"ap_sess", apSessFill, false, 0},
			{"artifact_person_week", insertArtifactPersonWeek, false, 0},
			{"artifact_week", insertArtifactWeek, false, 2},
			{"team_week", insertTeamWeek, false, 1},
		} {
			ins := ins
			phase(ins.name, func() error {
				_, err := s.db.ExecContext(ctx, renderSQL(ins, ranges), insArgs(ins, ranges, labels)...)
				return err
			})
		}
		phase("recomputeFirstSeen", func() error {
			_, err := s.db.ExecContext(ctx, `DELETE FROM artifact_first_seen`)
			if err != nil {
				return err
			}
			_, err = s.db.ExecContext(ctx, `
INSERT INTO artifact_first_seen (artifact, kind, first_week, is_org, is_builtin)
SELECT artifact, kind, MIN(week), MAX(is_org), MAX(is_builtin)
FROM artifact_week
GROUP BY artifact, kind`)
			return err
		})
	}
}
