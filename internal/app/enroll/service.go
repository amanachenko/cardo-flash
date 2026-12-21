// Package enroll holds the two enrollment use cases.
//
// service.go is the server half of POST /v1/enroll: it validates the address shape, hashes the
// email with the ingest salt into a pseudonym, and upserts the enrollment row. The email exists
// only as a function argument and never appears in a value this package returns, stores or
// wraps in an error — the rule that an email is never stored holds by construction.
//
// client.go is the developer half (the `enroll` subcommand): the one-server binding, the
// settings merge, the one-time POST and the --switch/--remove paths. It depends on domain,
// port and stdlib only; the HTTP and settings adapters are injected behind the small
// interfaces declared beside their one consumer here (ARCH.md).
package enroll

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/port"
)

// Hasher turns an actor identifier into a stable pseudonym (internal/platform/pseudonym.Hasher).
// Declared here so the use case can be tested without the real salt.
type Hasher interface {
	Hash(actorID string) (string, error)
}

// EnrollmentWriter is the enroll endpoint's one capability: record one enrollment. It is the
// Enroll method of port.EnrollmentStore — this use case depends on the method it calls, not on
// the union port (ARCH.md: one small interface per consumer). The sqlite store satisfies it.
type EnrollmentWriter interface {
	Enroll(ctx context.Context, e domain.Enrollment) error
}

// ErrBadEmail is returned for an address that does not look like one. The value itself is
// deliberately absent from the message: errors travel to HTTP responses and operator consoles.
var ErrBadEmail = errors.New("a valid email address is required")

// ErrUnknownKey answers a request for a new page link whose key the server does not hold: none
// was ever issued, or a later enrollment of the same person replaced it. It says nothing more.
var ErrUnknownKey = errors.New("the server does not know this machine's key; enroll it again with a new invite")

// Service is the server-side enrollment use case.
type Service struct {
	store    EnrollmentWriter
	clock    port.Clock
	hasher   Hasher
	serverID string
}

// New wires the use case. serverID is this server's id — the row records where the person
// enrolled, from the server's own config, never from the request.
func New(store EnrollmentWriter, clock port.Clock, hasher Hasher, serverID string) Service {
	return Service{store: store, clock: clock, hasher: hasher, serverID: serverID}
}

// Prepare validates one address and returns its pseudonym without writing anything. The HTTP
// handler uses it to reserve a one-time invite before recording the enrollment; keeping the hash
// here means the handler never sees an email after the request.
func (s Service) Prepare(email string) (string, error) {
	if !looksLikeEmail(email) {
		return "", ErrBadEmail
	}
	pseudonym, err := s.hasher.Hash(email)
	if err != nil {
		return "", fmt.Errorf("hash email: %w", err)
	}
	return pseudonym, nil
}

// Record writes one already-prepared enrollment. It is the second half of Prepare; callers that
// have no invite can use Enroll, which does both.
func (s Service) Record(ctx context.Context, pseudonym, appVersion string) (domain.Enrollment, error) {
	if pseudonym == "" {
		return domain.Enrollment{}, ErrBadEmail
	}
	now := s.clock.Now().Unix()
	e := domain.Enrollment{
		Pseudonym:  pseudonym,
		ServerID:   s.serverID,
		EnrolledAt: now,
		LastSeenAt: now,
		AppVersion: appVersion,
		Status:     "active",
	}
	if err := s.store.Enroll(ctx, e); err != nil {
		return domain.Enrollment{}, err
	}
	return e, nil
}

// Enroll hashes the email and upserts the enrollment (ENTITIES.md: enrollments). appVersion is
// the cardo-flash version that ran the enrollment on the developer machine. The returned Enrollment carries the
// pseudonym — never the address it came from.
func (s Service) Enroll(ctx context.Context, email, appVersion string) (domain.Enrollment, error) {
	pseudonym, err := s.Prepare(email)
	if err != nil {
		return domain.Enrollment{}, err
	}
	return s.Record(ctx, pseudonym, appVersion)
}

// looksLikeEmail is the shape check Cardo's internal/pseudonym/identity.go applies before it
// hashes: something, an @, something, a dot. Kept here so the refusal happens before any hashing
// and without echoing the value.
func looksLikeEmail(addr string) bool {
	addr = strings.ToLower(strings.TrimSpace(addr))
	at := strings.Index(addr, "@")
	return at >= 1 && at < len(addr)-1 && strings.Contains(addr[at+1:], ".")
}
