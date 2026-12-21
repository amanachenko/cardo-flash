// One enrollment on real SQLite (port.EnrollmentStore). The email has already been hashed before
// it reaches this adapter — the pseudonym is the identity and nothing here can store an address
// even by accident: the query takes no email column and domain.Enrollment carries none.
package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// Enroll upserts one enrollment row (queries.sql: UpsertEnrollment). A repeat enrollment refreshes
// the binding and revives a removed row; the first enrolled_at and the owner's team label survive.
func (s *Store) Enroll(ctx context.Context, e domain.Enrollment) error {
	err := New(s.db).UpsertEnrollment(ctx, UpsertEnrollmentParams{
		Pseudonym:  e.Pseudonym,
		ServerID:   e.ServerID,
		EnrolledAt: e.EnrolledAt,
		LastSeenAt: ni(e.LastSeenAt),
		AppVersion: ns(e.AppVersion),
	})
	if err != nil {
		return fmt.Errorf("upsert enrollment %s: %w", e.Pseudonym, err)
	}
	return nil
}

// ni is the int64 counterpart of ns (rollup_read.go).
func ni(v int64) sql.NullInt64 {
	if v == 0 {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: v, Valid: true}
}
