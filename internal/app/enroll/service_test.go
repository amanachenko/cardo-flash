package enroll

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// fakes: one per port, beside the test that needs them (ARCH.md: Fake strategy).

type fakeStore struct {
	rows []domain.Enrollment
	err  error
}

func (f *fakeStore) Enroll(_ context.Context, e domain.Enrollment) error {
	if f.err != nil {
		return f.err
	}
	f.rows = append(f.rows, e)
	return nil
}

type fakeClock struct{ at time.Time }

func (f fakeClock) Now() time.Time { return f.at }

type fakeHasher struct {
	got []string
	err error
}

// Hash stands in for the real salted hash: one-way by construction, so the "no address reaches
// storage" assertions below cannot pass by accident.
func (f *fakeHasher) Hash(actorID string) (string, error) {
	f.got = append(f.got, actorID)
	if f.err != nil {
		return "", f.err
	}
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(actorID))))
	return hex.EncodeToString(sum[:8]), nil
}

func TestEnrollHashesAndUpserts(t *testing.T) {
	store := &fakeStore{}
	hasher := &fakeHasher{}
	svc := New(store, fakeClock{at: time.Unix(1700000000, 0)}, hasher, "server-1")

	e, err := svc.Enroll(context.Background(), "Dev@Example.ORG", "0.2.0")
	if err != nil {
		t.Fatalf("Enroll: %v", err)
	}
	if len(hasher.got) != 1 || hasher.got[0] != "Dev@Example.ORG" {
		t.Fatalf("hasher input = %v, want the address once (normalization is the hasher's)", hasher.got)
	}
	want, _ := (&fakeHasher{}).Hash("Dev@Example.ORG")
	if e.Pseudonym != want {
		t.Errorf("Pseudonym = %q, want the hasher's %q", e.Pseudonym, want)
	}
	if e.ServerID != "server-1" {
		t.Errorf("ServerID = %q, want the server's own id, never the request's", e.ServerID)
	}
	if e.EnrolledAt != 1700000000 || e.LastSeenAt != 1700000000 {
		t.Errorf("stamps = %d/%d, want the clock's", e.EnrolledAt, e.LastSeenAt)
	}
	if e.AppVersion != "0.2.0" || e.Status != "active" {
		t.Errorf("Enrollment = %+v, want app_version and active", e)
	}
	if len(store.rows) != 1 {
		t.Fatalf("store rows = %d, want 1", len(store.rows))
	}
	// The row that reaches storage carries no address in any field.
	for _, v := range []string{store.rows[0].Pseudonym, store.rows[0].ServerID, store.rows[0].AppVersion, store.rows[0].Team} {
		if strings.Contains(v, "@") {
			t.Errorf("stored field %q contains an @; the email must be gone before storage", v)
		}
	}
}

func TestEnrollRejectsBadAddressesWithoutReachingStorage(t *testing.T) {
	for _, addr := range []string{"", "not-an-email", "a@b", "@example.org", "dev@", " "} {
		store := &fakeStore{}
		hasher := &fakeHasher{}
		svc := New(store, fakeClock{}, hasher, "server-1")
		_, err := svc.Enroll(context.Background(), addr, "0.2.0")
		if !errors.Is(err, ErrBadEmail) {
			t.Errorf("Enroll(%q) error = %v, want ErrBadEmail", addr, err)
		}
		if len(store.rows) != 0 || len(hasher.got) != 0 {
			t.Errorf("Enroll(%q) reached hashing or storage; the refusal must happen before both", addr)
		}
		if addr != "" && strings.TrimSpace(addr) != "" && strings.Contains(err.Error(), addr) {
			t.Errorf("error for %q echoes the address: %v", addr, err)
		}
	}
}

func TestEnrollErrorCarriesNoAddress(t *testing.T) {
	addr := "someone-secret@example.org"
	store := &fakeStore{err: errors.New("disk full")}
	svc := New(store, fakeClock{}, &fakeHasher{}, "server-1")
	_, err := svc.Enroll(context.Background(), addr, "0.2.0")
	if err == nil {
		t.Fatal("Enroll succeeded against a failing store")
	}
	if strings.Contains(err.Error(), "someone-secret") || strings.Contains(err.Error(), addr) {
		t.Errorf("storage error echoes the address: %v", err)
	}
}
