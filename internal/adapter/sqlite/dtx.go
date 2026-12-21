package sqlite

import "database/sql"

// DB exposes the raw handle for adapter wiring: the github and pricing adapters take the sqlc
// DBTX shape, and cmd wires them over the same single SQLite file. Nothing but wiring uses this.
func (s *Store) DB() *sql.DB { return s.db }
