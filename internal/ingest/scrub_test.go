package ingest

// The email tripwire and the identity scrub. Two rules are held to here: an email address is
// hashed before anything is written and never stored, and a value shaped like an address that
// survives the scrub refuses the whole batch — its clean records included.

import (
	"strings"
	"testing"
)

func TestEmailShapeMatchesAddresses(t *testing.T) {
	yes := []string{
		"person@example.com",
		"Marker.Person@Example-Corp.EXAMPLE",
		"a.b+c@sub.domain.example",
		"  padded@example.org  ",
	}
	for _, s := range yes {
		if !emailShape.MatchString(s) {
			t.Errorf("emailShape misses %q", s)
		}
	}
	no := []string{
		"not an address",
		"toolu_01ABC",
		"claude-sonnet-5",
		"someone at example dot com",
	}
	for _, s := range no {
		if emailShape.MatchString(s) {
			t.Errorf("emailShape fires on %q", s)
		}
	}
}

func TestDropIdentityHashesAndDeletes(t *testing.T) {
	attrs := map[string]any{
		"User.Email":              "  Marker.Person@Example-Corp.EXAMPLE ",
		"user.account_uuid":       "uuid-123",
		"user.account_id":         "42",
		"user.id":                 "device",
		"user.groups":             []any{"a"},
		"host.name":               "mark-laptop",
		"vcs.repository.url.full": "https://github.com/acme/widgets.git",
		"cardo.repo":              "github.com/acme/widgets",
		"cardo.repo.class":        "org",
		"user.pseudonym":          "forged-by-the-sender",
		"prompt":                  "CONTENT-MARKER",
		"session.id":              "sess-1",
	}
	found := dropIdentity(attrs)
	if found != "  Marker.Person@Example-Corp.EXAMPLE " {
		t.Errorf("found = %q, want the raw address for hashing", found)
	}
	for k := range attrs {
		lower := strings.ToLower(k)
		if strings.Contains(lower, "email") || strings.HasPrefix(lower, "vcs.") ||
			strings.HasPrefix(lower, "cardo.repo") || lower == "host.name" || lower == "user.pseudonym" {
			t.Errorf("%q survived dropIdentity", k)
		}
	}
	if attrs["session.id"] != "sess-1" {
		t.Errorf("an unrelated attribute was dropped: %v", attrs)
	}
	// A mixed-case and padded address normalizes to the same pseudonym as its clean form.
	h := testHasher(t)
	fromRaw, err := h.Hash(found)
	if err != nil {
		t.Fatal(err)
	}
	fromClean, err := h.Hash("marker.person@example-corp.example")
	if err != nil {
		t.Fatal(err)
	}
	if fromRaw != fromClean {
		t.Error("the same person under mixed case gets two pseudonyms")
	}
}

func TestTripwireRefusesAnAddressThatSurvived(t *testing.T) {
	err := tripwire("logs", []string{"sess-1", "Marker.Person@Example-Corp.EXAMPLE"})
	if err == nil {
		t.Fatal("the tripwire let an email-shaped value pass")
	}
	leak, ok := err.(ErrIdentityLeak)
	if !ok {
		t.Fatalf("error = %T, want ErrIdentityLeak", err)
	}
	if leak.Surface != "logs" {
		t.Errorf("surface = %q", leak.Surface)
	}
	msg := err.Error()
	if strings.Contains(strings.ToLower(msg), "example-corp") || strings.Contains(msg, "Marker.Person") {
		t.Errorf("the refusal names the address: %q", msg)
	}
	if !strings.Contains(msg, "email tripwire") {
		t.Errorf("the refusal does not name the tripwire: %q", msg)
	}
}

func TestTripwirePassesCleanValues(t *testing.T) {
	if err := tripwire("hook", []string{"sess-1", "acme-release-notes", "prompt_input_exit"}); err != nil {
		t.Errorf("the tripwire refused clean values: %v", err)
	}
}

func TestValuesWalksNestedStructures(t *testing.T) {
	m := map[string]any{
		"a": "top",
		"b": map[string]any{"c": "nested"},
		"d": []any{"in-array", 7},
	}
	got := values(m)
	want := map[string]bool{"top": true, "nested": true, "in-array": true}
	if len(got) != 3 {
		t.Fatalf("values = %v, want the three strings", got)
	}
	for _, v := range got {
		if !want[v] {
			t.Errorf("unexpected value %q", v)
		}
	}
}
