package sqlite

import (
	"context"
	"fmt"
	"strconv"

	"github.com/amanachenko/cardo-flash/internal/app/ui"
)

// TimelineEntries is every hand entry and recorded change, oldest first.
func (s *Store) TimelineEntries(ctx context.Context) ([]ui.TimelineEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, day, title, COALESCE(note, ''), COALESCE(target, ''), COALESCE(goal, '') FROM timeline_entries ORDER BY day, id`)
	if err != nil {
		return nil, fmt.Errorf("timeline entries: %w", err)
	}
	defer rows.Close()
	var out []ui.TimelineEntry
	for rows.Next() {
		var e ui.TimelineEntry
		if err := rows.Scan(&e.ID, &e.Day, &e.Title, &e.Note, &e.Target, &e.Goal); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AddTimelineEntry stores one hand entry, or one change with what it touched, and audits it.
func (s *Store) AddTimelineEntry(ctx context.Context, e ui.TimelineEntry) (int64, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO timeline_entries (day, title, note, target, goal) VALUES (?, ?, ?, ?, ?)`,
		e.Day, e.Title, e.Note, nullableStr(e.Target), nullableStr(e.Goal))
	if err != nil {
		return 0, fmt.Errorf("add timeline entry: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	what := e.Day + " " + e.Title
	if e.Target != "" {
		what += " (" + e.Target + ")"
	}
	return id, s.audit(ctx, "timeline:"+strconv.FormatInt(id, 10), what)
}

// DeleteTimelineEntry removes one hand entry or recorded change and audits it.
func (s *Store) DeleteTimelineEntry(ctx context.Context, id int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM timeline_entries WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete timeline entry: %w", err)
	}
	return s.audit(ctx, "timeline:"+strconv.FormatInt(id, 10), "deleted")
}
