// Developer invitations: one-time enrollment links created by the owner. The raw token is
// returned once and only its SHA-256 is stored. This file is hand-written plumbing beside the
// sqlc-generated queries; it never stores an email, a prompt or an admin token.
package sqlite

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

const defaultInviteTTL = 7 * 24 * time.Hour

// ErrInviteUnavailable is returned for a token that is unknown, expired, used or revoked. The
// caller must not distinguish these states to the holder.
var ErrInviteUnavailable = errors.New("invite is not available")

func hashInvite(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func newInviteHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("random: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// MintEnrollInvite creates a one-time invite and returns the raw token exactly once. ttl <= 0
// means the default seven days; there is no non-expiring invite from the UI.
func (s *Store) MintEnrollInvite(ctx context.Context, label string, ttl time.Duration) (string, string, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		label = "Developer"
	}
	if ttl <= 0 {
		ttl = defaultInviteTTL
	}
	raw, err := newInviteHex(32)
	if err != nil {
		return "", "", err
	}
	id, err := newInviteHex(16)
	if err != nil {
		return "", "", err
	}
	now := time.Now().Unix()
	if err := New(s.db).InsertEnrollInvite(ctx, InsertEnrollInviteParams{
		ID:        id,
		TokenHash: hashInvite(raw),
		Label:     label,
		CreatedAt: now,
		ExpiresAt: sql.NullInt64{Int64: now + int64(ttl.Seconds()), Valid: true},
	}); err != nil {
		return "", "", fmt.Errorf("mint invite: %w", err)
	}
	if err := s.audit(ctx, "enroll_invite:"+id, "minted"); err != nil {
		return "", "", err
	}
	return raw, id, nil
}

// ListEnrollInvites returns the owner-visible rows; it never returns a raw token or hash.
func (s *Store) ListEnrollInvites(ctx context.Context) ([]domain.EnrollInvite, error) {
	rows, err := New(s.db).ListEnrollInvites(ctx)
	if err != nil {
		return nil, fmt.Errorf("list invites: %w", err)
	}
	out := make([]domain.EnrollInvite, 0, len(rows))
	for _, r := range rows {
		inv := domain.EnrollInvite{
			ID:        r.ID,
			Label:     r.Label,
			CreatedAt: r.CreatedAt,
		}
		if r.ExpiresAt.Valid {
			inv.ExpiresAt = r.ExpiresAt.Int64
		}
		if r.UsedAt.Valid {
			inv.UsedAt = r.UsedAt.Int64
		}
		if r.RevokedAt.Valid {
			inv.RevokedAt = r.RevokedAt.Int64
		}
		out = append(out, inv)
	}
	return out, nil
}

// FindEnrollInvite returns the invite row in any state: used, expired or revoked. It exists only
// for GET /enroll.sh: a used invite cannot be spent again, but its holder may still download the
// script for an enrolled machine (`--me` and `--remove`, with no token in it), revoked since or
// not. An invite that was never used, and is expired or revoked, still answers 404 there.
func (s *Store) FindEnrollInvite(ctx context.Context, raw string) (domain.EnrollInvite, error) {
	if strings.TrimSpace(raw) == "" {
		return domain.EnrollInvite{}, ErrInviteUnavailable
	}
	r, err := New(s.db).FindEnrollInviteByHash(ctx, hashInvite(raw))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.EnrollInvite{}, ErrInviteUnavailable
	}
	if err != nil {
		return domain.EnrollInvite{}, fmt.Errorf("find invite: %w", err)
	}
	inv := domain.EnrollInvite{ID: r.ID, Label: r.Label, CreatedAt: r.CreatedAt}
	if r.ExpiresAt.Valid {
		inv.ExpiresAt = r.ExpiresAt.Int64
	}
	if r.UsedAt.Valid {
		inv.UsedAt = r.UsedAt.Int64
	}
	if r.RevokedAt.Valid {
		inv.RevokedAt = r.RevokedAt.Int64
	}
	return inv, nil
}

// ResolveEnrollInvite looks up a raw invite token and refuses unknown, expired, used or revoked
// tokens. The caller receives only the invite ID, which it can consume after enrollment succeeds.
func (s *Store) ResolveEnrollInvite(ctx context.Context, raw string) (domain.EnrollInvite, error) {
	if strings.TrimSpace(raw) == "" {
		return domain.EnrollInvite{}, ErrInviteUnavailable
	}
	r, err := New(s.db).FindEnrollInviteByHash(ctx, hashInvite(raw))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.EnrollInvite{}, ErrInviteUnavailable
	}
	if err != nil {
		return domain.EnrollInvite{}, fmt.Errorf("resolve invite: %w", err)
	}
	inv := domain.EnrollInvite{ID: r.ID, Label: r.Label, CreatedAt: r.CreatedAt}
	if r.ExpiresAt.Valid {
		inv.ExpiresAt = r.ExpiresAt.Int64
	}
	if r.UsedAt.Valid {
		inv.UsedAt = r.UsedAt.Int64
	}
	if r.RevokedAt.Valid {
		inv.RevokedAt = r.RevokedAt.Int64
	}
	now := time.Now().Unix()
	if inv.UsedAt > 0 || inv.RevokedAt > 0 || (inv.ExpiresAt > 0 && inv.ExpiresAt <= now) {
		return domain.EnrollInvite{}, ErrInviteUnavailable
	}
	return inv, nil
}

// ConsumeEnrollInvite marks a valid invite used; it is a compare-and-set, so two simultaneous
// enrollments cannot both spend the same link. reservation is a random value the caller made for
// this one request; it lets Release and Settle touch only the reservation they own.
func (s *Store) ConsumeEnrollInvite(ctx context.Context, id, reservation string) error {
	now := time.Now().Unix()
	n, err := New(s.db).ConsumeEnrollInvite(ctx, ConsumeEnrollInviteParams{
		UsedAt:      sql.NullInt64{Int64: now, Valid: true},
		Reservation: sql.NullString{String: reservation, Valid: reservation != ""},
		ID:          id,
		ExpiresAt:   sql.NullInt64{Int64: now, Valid: true},
	})
	if err != nil {
		return fmt.Errorf("consume invite: %w", err)
	}
	if n != 1 {
		return ErrInviteUnavailable
	}
	// The reservation is the authoritative write. A failure to append the audit row must not
	// turn a successful one-time reservation into a 500 that leaves the caller unable to enroll.
	_ = s.audit(ctx, "enroll_invite:"+id, "used")
	return nil
}

// ReleaseEnrollInvite undoes a reservation when recording the enrollment failed. The predicate
// includes the reservation, so this can never release an invite another request spent.
func (s *Store) ReleaseEnrollInvite(ctx context.Context, id, reservation string) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE enroll_invites
SET used_at = NULL, reservation = NULL
WHERE id = ? AND reservation = ? AND revoked_at IS NULL`, id, reservation)
	if err != nil {
		return fmt.Errorf("release invite: %w", err)
	}
	return nil
}

// SettleEnrollInvite runs once the enrollment is recorded. It clears the label and the
// reservation: the invite's use time matches the enrollment's to the second, so a label such as
// a person's name would otherwise tie that name to their pseudonym for anyone holding the
// database. The Settings list then shows the invite as used, with no label.
func (s *Store) SettleEnrollInvite(ctx context.Context, id, reservation string) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE enroll_invites
SET label = '', reservation = NULL
WHERE id = ? AND reservation = ? AND used_at IS NOT NULL`, id, reservation)
	if err != nil {
		return fmt.Errorf("settle invite: %w", err)
	}
	return nil
}

// forgetInviteUsers brings a database from a release that kept the pseudonym of whoever used an
// invite: it clears the labels of used invites and drops the column. Idempotent; it runs after
// the schema, which has already added the reservation column such a database lacks.
func forgetInviteUsers(ctx context.Context, conn *sql.Conn) error {
	var n int
	if err := conn.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('enroll_invites') WHERE name = 'used_pseudonym'`).Scan(&n); err != nil {
		return fmt.Errorf("inspect enroll_invites: %w", err)
	}
	if n == 0 {
		return nil
	}
	if _, err := conn.ExecContext(ctx, `UPDATE enroll_invites SET label = '' WHERE used_at IS NOT NULL`); err != nil {
		return fmt.Errorf("clear used invite labels: %w", err)
	}
	if _, err := conn.ExecContext(ctx, `ALTER TABLE enroll_invites DROP COLUMN used_pseudonym`); err != nil {
		return fmt.Errorf("drop enroll_invites.used_pseudonym: %w", err)
	}
	return nil
}

// RevokeEnrollInvite makes an invite unusable. It is idempotent enough for the UI: a second
// revoke simply reports that there is nothing active.
func (s *Store) RevokeEnrollInvite(ctx context.Context, id string) error {
	n, err := New(s.db).RevokeEnrollInvite(ctx, RevokeEnrollInviteParams{
		RevokedAt: sql.NullInt64{Int64: time.Now().Unix(), Valid: true},
		ID:        id,
	})
	if err != nil {
		return fmt.Errorf("revoke invite: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("invite is already used or revoked")
	}
	return s.audit(ctx, "enroll_invite:"+id, "revoked")
}
