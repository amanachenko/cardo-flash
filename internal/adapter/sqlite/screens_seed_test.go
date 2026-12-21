// TestScreensSeed builds the 1M-row database the screenshots are taken against (the
// acceptance: "screenshots of all six screens at 1M rows"). It is gated on an environment
// variable so the normal test run never seeds 1M rows anywhere:
//
//	CARDO_FLASH_SCREEN_DB=/path/to/data-dir/cardo-flash.db \
//	CARDO_FLASH_SCREEN_TOKEN=/path/to/me-token.txt \
//	go test ./internal/adapter/sqlite -run TestScreensSeed -count=1 -timeout 30m
//
// The rollups are rebuilt after the raw seed, three rollout rows and three personal links are
// added so every Settings panel has real rows, and the minted /me token is written to the token
// file (raw, once — the database keeps only its hash, like production).

package sqlite

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/app/ui"
)

func TestScreensSeed(t *testing.T) {
	path := os.Getenv("CARDO_FLASH_SCREEN_DB")
	if path == "" {
		t.Skip("set CARDO_FLASH_SCREEN_DB to seed the screenshot database")
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()

	benchSeed(t, s, 1_000_000)

	weeks := spanWeeks(t, s)
	start := time.Now()
	if err := s.RebuildWeeks(ctx, weeks); err != nil {
		t.Fatal(err)
	}
	t.Logf("rollup rebuild for %d weeks: %s", len(weeks), time.Since(start).Round(time.Millisecond))

	// Rollout rows and personal links so the Settings panels have real rows.
	for _, r := range [][5]string{
		{"/review", "command", "2026-11-03", "org", "official review flow"},
		{"bench-art-3", "skill", "2026-10-14", "chosen", "platform team built"},
		{"bench-art-7", "command", "2026-09-02", "org", "approved connector"},
	} {
		err := s.PutRollout(ctx, ui.RolloutRow{Artifact: r[0], Kind: r[1], Arrived: r[2], Mode: r[3], Note: r[4]})
		if err != nil {
			t.Fatal(err)
		}
	}

	// Mint links for codes that actually have person rows (the bench's bench-p1 runs only
	// service sessions, so it never appears in person_week — /me would show nothing).
	rows, err := s.db.QueryContext(ctx, `
SELECT DISTINCT pseudonym FROM person_week INDEXED BY idx_person_week_week
WHERE week > '' ORDER BY pseudonym LIMIT 3`)
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		codes = append(codes, c)
	}
	rows.Close()
	if len(codes) < 3 {
		t.Fatalf("need 3 person codes for the links, got %v", codes)
	}

	meToken := ""
	for i, code := range codes {
		token, err := s.MintPersonalToken(ctx, code)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			meToken = token
		}
	}
	// Developer invites so the Settings -> Developers table is visible in the screenshot.
	for _, label := range []string{"Sam, backend", "Mia, design"} {
		if _, _, err := s.MintEnrollInvite(ctx, label, 7*24*time.Hour); err != nil {
			t.Fatal(err)
		}
	}

	if p := os.Getenv("CARDO_FLASH_SCREEN_TOKEN"); p != "" && meToken != "" {
		if err := os.WriteFile(p, []byte(meToken), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// One artifact row to open in the screenshots.
	var name, kind string
	err = s.db.QueryRowContext(ctx, `
SELECT artifact, kind FROM artifact_week INDEXED BY idx_artifact_week_week
WHERE week = ? AND is_org = 1 AND people >= 5 ORDER BY people DESC LIMIT 1`,
		string(rollup.WeekOf(time.Now()))).Scan(&name, &kind)
	if err != nil {
		t.Fatalf("find an artifact for the screenshot: %v", err)
	}
	t.Logf("screenshot artifact: /artifacts/%s/%s", kind, name)
}
