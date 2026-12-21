package sqlite

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOpenAppliesPragmasAndSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "cardo-flash.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()

	var journal string
	if err := s.db.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		t.Fatalf("journal_mode: %v", err)
	}
	if journal != "wal" {
		t.Errorf("journal_mode = %q, want wal", journal)
	}
	var pageSize int
	if err := s.db.QueryRow("PRAGMA page_size").Scan(&pageSize); err != nil {
		t.Fatalf("page_size: %v", err)
	}
	if pageSize != 8192 {
		t.Errorf("page_size = %d, want 8192", pageSize)
	}
	// The per-connection pragmas from SPEC.md ride the DSN and apply to every pooled connection.
	for _, tc := range []struct {
		pragma string
		want   int64
	}{
		{"PRAGMA synchronous", 1},       // NORMAL
		{"PRAGMA temp_store", 2},        // MEMORY
		{"PRAGMA cache_size", -65536},   // KiB, negative
		{"PRAGMA mmap_size", 268435456}, //
	} {
		var got int64
		if err := s.db.QueryRow(tc.pragma).Scan(&got); err != nil {
			t.Fatalf("%s: %v", tc.pragma, err)
		}
		if got != tc.want {
			t.Errorf("%s = %d, want %d", tc.pragma, got, tc.want)
		}
	}
	var userVersion int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&userVersion); err != nil {
		t.Fatalf("user_version: %v", err)
	}
	if userVersion != schemaVersion {
		t.Errorf("user_version = %d, want %d", userVersion, schemaVersion)
	}
	for _, table := range []string{"settings", "sessions", "person_week"} {
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil {
			t.Fatalf("sqlite_master: %v", err)
		}
		if n != 1 {
			t.Errorf("table %s missing after schema apply", table)
		}
	}
}

func TestProbeWriteReadLeavesNoResidue(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "cardo-flash.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()

	for i := 0; i < 3; i++ {
		if err := s.ProbeWriteRead(context.Background()); err != nil {
			t.Fatalf("probe %d: %v", i, err)
		}
	}
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM settings`).Scan(&n); err != nil {
		t.Fatalf("count settings: %v", err)
	}
	if n != 0 {
		t.Errorf("settings holds %d rows after probes, want 0", n)
	}
}

func TestProbeFailsOnClosedDatabase(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "cardo-flash.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := s.ProbeWriteRead(context.Background()); err == nil {
		t.Fatal("probe on a closed database must fail")
	}
}
