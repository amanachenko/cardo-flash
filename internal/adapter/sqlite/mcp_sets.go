package sqlite

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// fillMCPSetWeek builds mcp_set_week for the weeks in wk_sessions: each session with a turn
// goes under the set of MCP servers it called, and each set and week keeps its sessions, people
// and the median of the tokens its sessions started with (sess_stats.start_context). It runs in
// Go because SQLite has no median; the set is read from the calls' names (mcp__<server>__<tool>).
func fillMCPSetWeek(ctx context.Context, tx queryExec) error {
	servers := map[string]map[string]bool{}
	rows, err := tx.QueryContext(ctx, `
SELECT DISTINCT c.session_id, c.tool_name
FROM wk_sessions w
JOIN tool_calls c INDEXED BY idx_tool_calls_session_ts ON c.session_id = w.session_id
WHERE c.tool_name LIKE 'mcp\_\_%' ESCAPE '\'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var sid, tool string
		if err := rows.Scan(&sid, &tool); err != nil {
			rows.Close()
			return err
		}
		if srv := mcpServerOf(tool); srv != "" {
			if servers[sid] == nil {
				servers[sid] = map[string]bool{}
			}
			servers[sid][srv] = true
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}

	type key struct{ week, set string }
	type group struct {
		starts []int64
		people map[string]bool
	}
	groups := map[key]*group{}
	rows, err = tx.QueryContext(ctx, `
SELECT w.week, w.session_id, w.pseudonym, ss.start_context
FROM wk_sessions w JOIN sess_stats ss ON ss.session_id = w.session_id
WHERE ss.turns > 0`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var week, sid, who string
		var start int64
		if err := rows.Scan(&week, &sid, &who, &start); err != nil {
			rows.Close()
			return err
		}
		names := make([]string, 0, len(servers[sid]))
		for n := range servers[sid] {
			names = append(names, n)
		}
		sort.Strings(names)
		k := key{week, strings.Join(names, ",")}
		g := groups[k]
		if g == nil {
			g = &group{people: map[string]bool{}}
			groups[k] = g
		}
		g.starts = append(g.starts, start)
		g.people[who] = true
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for k, g := range groups {
		sort.Slice(g.starts, func(i, j int) bool { return g.starts[i] < g.starts[j] })
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO mcp_set_week (week, servers, sessions, people, start_p50) VALUES (?, ?, ?, ?, ?)`,
			k.week, k.set, len(g.starts), len(g.people), medianInt(g.starts)); err != nil {
			return err
		}
	}
	return nil
}

// mcpServerOf is the server of an MCP tool name: "mcp__jira__search" is "jira". A name without
// the second separator has no server.
func mcpServerOf(tool string) string {
	rest, ok := strings.CutPrefix(tool, "mcp__")
	if !ok {
		return ""
	}
	srv, _, ok := strings.Cut(rest, "__")
	if !ok {
		return ""
	}
	return srv
}

// medianInt is the median of sorted values; an even count averages the middle two.
func medianInt(sorted []int64) int64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

// MCPSetWeeks reads mcp_set_week for weeks from..to, week then sessions descending.
func (s *Store) MCPSetWeeks(ctx context.Context, from, to domain.Week) ([]domain.MCPSetWeek, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT week, servers, sessions, people, start_p50 FROM mcp_set_week
WHERE week >= ? AND week <= ? ORDER BY week, sessions DESC, servers`, string(from), string(to))
	if err != nil {
		return nil, fmt.Errorf("mcp set weeks %s..%s: %w", from, to, err)
	}
	defer rows.Close()
	var out []domain.MCPSetWeek
	for rows.Next() {
		var r domain.MCPSetWeek
		var week string
		if err := rows.Scan(&week, &r.Servers, &r.Sessions, &r.People, &r.StartP50); err != nil {
			return nil, err
		}
		r.Week = domain.Week(week)
		out = append(out, r)
	}
	return out, rows.Err()
}
