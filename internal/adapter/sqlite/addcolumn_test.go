package sqlite

import (
	"path/filepath"
	"testing"
)

// A database written before a column existed gets it on the next Open (no migration chain).
func TestOpenAddsColumnsAnOlderDatabaseLacks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Recreate delivery_week the way the first release wrote it: no people column.
	for _, q := range []string{
		`DROP INDEX IF EXISTS idx_delivery_week_cover`,
		`DROP TABLE delivery_week`,
		`CREATE TABLE delivery_week (week TEXT, repo TEXT, commits INTEGER, prs_opened INTEGER,
		   prs_merged INTEGER, median_merge_hours REAL, reverted INTEGER, claude_assisted INTEGER,
		   cost_usd REAL, sessions INTEGER, PRIMARY KEY (week, repo)) WITHOUT ROWID`,
		`INSERT INTO delivery_week VALUES ('2026-W10', 'api', 3, 0, 0, NULL, 0, 0, 0, 1)`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	s.Close()

	for range 2 { // idempotent: a second Open finds the column and adds nothing
		s, err = Open(path)
		if err != nil {
			t.Fatalf("reopen: %v", err)
		}
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('delivery_week') WHERE name = 'people'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("people columns = %d, want 1", n)
		}
		var commits int
		if err := s.db.QueryRow(`SELECT commits FROM delivery_week WHERE repo = 'api'`).Scan(&commits); err != nil || commits != 3 {
			t.Fatalf("the older row was not kept: %d, %v", commits, err)
		}
		s.Close()
	}
}

// A database from a release that kept the pseudonym of whoever used an invite loses that column
// and the labels of used invites on the next Open, and keeps the unused invites as they were.
func TestOpenForgetsWhoUsedAnInvite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`DROP INDEX IF EXISTS idx_enroll_invites_created`,
		`DROP TABLE enroll_invites`,
		`CREATE TABLE enroll_invites (id TEXT PRIMARY KEY, token_hash TEXT NOT NULL UNIQUE,
		   label TEXT NOT NULL, created_at INTEGER NOT NULL, expires_at INTEGER, used_at INTEGER,
		   used_pseudonym TEXT, revoked_at INTEGER) STRICT`,
		`INSERT INTO enroll_invites VALUES ('a', 'h1', 'Dana Example', 1, NULL, 5, 'p-dana', NULL)`,
		`INSERT INTO enroll_invites VALUES ('b', 'h2', 'Sam Example', 2, NULL, NULL, NULL, NULL)`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	s.Close()

	for range 2 { // idempotent
		s, err = Open(path)
		if err != nil {
			t.Fatalf("reopen: %v", err)
		}
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('enroll_invites') WHERE name = 'used_pseudonym'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatal("the used_pseudonym column is still there")
		}
		labels := map[string]string{}
		rows, err := s.db.Query(`SELECT id, label FROM enroll_invites`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id, label string
			if err := rows.Scan(&id, &label); err != nil {
				t.Fatal(err)
			}
			labels[id] = label
		}
		rows.Close()
		if labels["a"] != "" || labels["b"] != "Sam Example" {
			t.Fatalf("labels = %v, want the used invite's cleared and the unused one kept", labels)
		}
		s.Close()
	}
}

// An older database's covering index for delivery lacks spend_people: Open drops it and the
// schema builds it again with the column, so the page's read stays a covering search.
func TestOpenRebuildsAnOlderCoveringIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`DROP INDEX idx_delivery_week_cover`,
		`CREATE INDEX idx_delivery_week_cover ON delivery_week (week, repo, commits, prs_opened,
		   prs_merged, median_merge_hours, reverted, claude_assisted, cost_usd, sessions, people)`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	s.Close()
	for range 2 {
		s, err = Open(path)
		if err != nil {
			t.Fatalf("reopen: %v", err)
		}
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_index_info('idx_delivery_week_cover') WHERE name = 'spend_people'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatal("the covering index was not rebuilt with spend_people")
		}
		s.Close()
	}
}
