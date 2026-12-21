// Settings on real SQLite: the `settings` table is the single source of truth for tunables
// (SPEC: Settings). Set writes a settings_audit row naming the actor; the secret keys are
// recorded as "set" / "unset", never as values.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// secretKeys are write-only: the audit shows whether one is set, never what it is (SPEC:
// Settings — secrets write-only).
var secretKeys = map[string]bool{
	"admin_token": true,
	"git_token":   true,
}

// Get returns the value for a key. A missing key is the empty string with no error: every caller
// treats absence as "the owner never set it" and falls back to its default.
func (s *Store) Get(ctx context.Context, key string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read setting %q: %w", key, err)
	}
	return value, nil
}

// Set writes one setting and records the change. The old and new values are redacted to
// "set" / "unset" for the secret keys before they reach the audit.
func (s *Store) Set(ctx context.Context, key, value, actor string) error {
	old, err := s.Get(ctx, key)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO settings (key, value, updated_at) VALUES (?, ?, CAST(strftime('%s','now') AS INTEGER))
ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			key, value); err != nil {
			return fmt.Errorf("write setting %q: %w", key, err)
		}
		oldV, newV := old, value
		if secretKeys[key] {
			oldV = secretState(old)
			newV = secretState(value)
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO settings_audit (ts, key, old_value, new_value, actor)
VALUES (CAST(strftime('%s','now') AS INTEGER), ?, ?, ?, ?)`,
			key, oldV, newV, actor); err != nil {
			return fmt.Errorf("audit setting %q: %w", key, err)
		}
		return nil
	})
}

// Note records an admin action that changes no setting, such as a team CSV upload or a database
// export, in the same audit table, so what the admin did is on one record.
func (s *Store) Note(ctx context.Context, key, value, actor string) error {
	if _, err := s.db.ExecContext(ctx, `
INSERT INTO settings_audit (ts, key, old_value, new_value, actor)
VALUES (CAST(strftime('%s','now') AS INTEGER), ?, '', ?, ?)`,
		key, value, actor); err != nil {
		return fmt.Errorf("audit %q: %w", key, err)
	}
	return nil
}

// secretState renders a secret as "set" or "unset" — the only two states the audit may show.
func secretState(value string) string {
	if value == "" {
		return "unset"
	}
	return "set"
}

// scrubSecretAudit redacts secret values from audit rows written by older releases. It is
// idempotent and runs at Open before any page can read the audit table. Only the audit copy is
// rewritten; the live value in `settings` is deliberately left alone.
func scrubSecretAudit(ctx context.Context, conn *sql.Conn) error {
	for key := range secretKeys {
		if _, err := conn.ExecContext(ctx, `
UPDATE settings_audit
SET old_value = CASE WHEN old_value IS NULL OR old_value = '' THEN 'unset' ELSE 'set' END,
    new_value = CASE WHEN new_value IS NULL OR new_value = '' THEN 'unset' ELSE 'set' END
WHERE key = ?`, key); err != nil {
			return fmt.Errorf("scrub audit %q: %w", key, err)
		}
	}
	return nil
}
