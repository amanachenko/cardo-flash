package sqlite

// The enrollment upsert against real SQLite (queries.sql: UpsertEnrollment). What the row must
// do: one per person, refreshed on re-enrollment, the first enrolled_at kept, the owner's team
// label never touched, and a removed row revived - and no email column exists to put one in.

import (
	"context"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

type enrollmentRow struct {
	Pseudonym  string
	ServerID   string
	Team       string
	EnrolledAt int64
	LastSeenAt int64
	AppVersion string
	Status     string
	RemovedAt  int64
}

func readEnrollment(t *testing.T, s *Store, pseudonym string) (enrollmentRow, int) {
	t.Helper()
	rows, err := s.db.Query(`
SELECT pseudonym, server_id, COALESCE(team, ''), enrolled_at, COALESCE(last_seen_at, 0),
       COALESCE(app_version, ''), status, COALESCE(removed_at, 0)
FROM enrollments WHERE pseudonym = ?`, pseudonym)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer rows.Close()
	var got enrollmentRow
	n := 0
	for rows.Next() {
		n++
		if err := rows.Scan(&got.Pseudonym, &got.ServerID, &got.Team, &got.EnrolledAt, &got.LastSeenAt, &got.AppVersion, &got.Status, &got.RemovedAt); err != nil {
			t.Fatalf("scan: %v", err)
		}
	}
	return got, n
}

func TestEnrollUpsertsOneRowPerPerson(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if err := s.Enroll(ctx, domain.Enrollment{
		Pseudonym: "p-1", ServerID: "srv-1", EnrolledAt: 100, LastSeenAt: 100,
		AppVersion: "0.2.0", Status: "active",
	}); err != nil {
		t.Fatalf("first Enroll: %v", err)
	}
	// The owner labels the person; the label must survive a re-enrollment.
	if _, err := s.db.Exec(`UPDATE enrollments SET team = 'platform' WHERE pseudonym = 'p-1'`); err != nil {
		t.Fatal(err)
	}
	// Re-enrollment later: same person, fresh stamps and version.
	if err := s.Enroll(ctx, domain.Enrollment{
		Pseudonym: "p-1", ServerID: "srv-1", EnrolledAt: 900, LastSeenAt: 900,
		AppVersion: "0.3.0", Status: "active",
	}); err != nil {
		t.Fatalf("second Enroll: %v", err)
	}

	row, n := readEnrollment(t, s, "p-1")
	if n != 1 {
		t.Fatalf("rows = %d, want exactly one per person", n)
	}
	if row.EnrolledAt != 100 {
		t.Errorf("enrolled_at = %d, want the first enrollment's stamp (100)", row.EnrolledAt)
	}
	if row.LastSeenAt != 900 || row.AppVersion != "0.3.0" {
		t.Errorf("last_seen/app_version = %d/%q, want the re-enrollment's", row.LastSeenAt, row.AppVersion)
	}
	if row.Team != "platform" {
		t.Errorf("team = %q, want the owner's label preserved", row.Team)
	}
	if row.Status != "active" || row.RemovedAt != 0 {
		t.Errorf("status/removed_at = %q/%d, want active and cleared", row.Status, row.RemovedAt)
	}
}

func TestEnrollRevivesARemovedPerson(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.Enroll(ctx, domain.Enrollment{Pseudonym: "p-2", ServerID: "srv-1", EnrolledAt: 100, LastSeenAt: 100, Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE enrollments SET status = 'removed', removed_at = 500 WHERE pseudonym = 'p-2'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Enroll(ctx, domain.Enrollment{Pseudonym: "p-2", ServerID: "srv-1", EnrolledAt: 600, LastSeenAt: 600, Status: "active"}); err != nil {
		t.Fatal(err)
	}
	row, n := readEnrollment(t, s, "p-2")
	if n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
	if row.Status != "active" || row.RemovedAt != 0 {
		t.Errorf("status/removed_at = %q/%d, want the row revived", row.Status, row.RemovedAt)
	}
}

func TestEnrollmentTableHasNoEmailColumn(t *testing.T) {
	s := openTestStore(t)
	rows, err := s.db.Query(`SELECT name FROM pragma_table_info('enrollments')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		for _, banned := range []string{"email", "name", "user", "login", "address"} {
			if name == banned {
				t.Errorf("enrollments has a %q column; the pseudonym is the identity", name)
			}
		}
	}
}
