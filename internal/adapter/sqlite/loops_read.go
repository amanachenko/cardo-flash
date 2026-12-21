package sqlite

import (
	"context"
	"fmt"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// LoopWeeks reads one week of loop_week, most loops first.
func (s *Store) LoopWeeks(ctx context.Context, week domain.Week) ([]domain.LoopWeek, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT tool, repo, loops, sessions, people FROM loop_week
WHERE week = ? ORDER BY loops DESC, tool, repo`, string(week))
	if err != nil {
		return nil, fmt.Errorf("loop weeks %s: %w", week, err)
	}
	defer rows.Close()
	var out []domain.LoopWeek
	for rows.Next() {
		r := domain.LoopWeek{Week: week}
		if err := rows.Scan(&r.Tool, &r.Repo, &r.Loops, &r.Sessions, &r.People); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
