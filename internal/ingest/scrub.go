// The email tripwire and the OTLP identity scrub. The rule: an email address is never
// persisted and pseudonymization happens before storage, always. The tripwire is the second lock:
// if anything shaped like an email address is still present after the scrub, the whole request is
// refused — its clean records included — and the refusal names the tripwire, never the address.
// It should never fire; when it does, the scrub above is wrong and the operator has to hear about
// it. A filter that quietly dropped the record is the failure nobody would have noticed.
package ingest

import (
	"fmt"
	"regexp"
	"strings"
)

// ErrIdentityLeak is returned when a batch still carries an email-shaped value after the scrub.
// It deliberately does not name what it found: the error ends up in a log line.
type ErrIdentityLeak struct{ Surface string }

func (e ErrIdentityLeak) Error() string {
	return fmt.Sprintf("REFUSED - email tripwire: an email-shaped value survived the %s scrub, so the scrub misses a field. Nothing in this request is stored.", e.Surface)
}

// emailShape is the pattern the tripwire stops on — the same one the collector this contract was
// ported from used (Cardo's deploy/collector/config.yaml, transform/inv2_tripwire), so both
// paths stop on the same thing.
var emailShape = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)

// userAttrEmail names the one OTLP attribute that carries the person. It appears in this file
// only to be found, hashed and deleted — nothing anywhere writes it to storage
// (test/privacy_test.go scans the database file bytes to hold that line to it).
const userAttrEmail = "user.email"

// IdentityAttr is the same name for a sender that has to put the person on a record before it
// reaches this scrub (the transcript importer, internal/app/backfill).
const IdentityAttr = userAttrEmail

// tripwire scans every value that survived the scrub. One email-shaped value refuses the whole
// request: a partial scrub is the exact failure the tripwire exists to prevent.
//
// The cheap scan cannot let an address past: every string emailShape matches contains a literal
// '@', so a value without one is provably clean and the regex only runs on the rest. This runs
// once per event on the hook path (import_test.go), where the pattern's cost is the tripwire's.
func tripwire(surface string, values []string) error {
	for _, v := range values {
		if strings.Contains(v, "@") && emailShape.MatchString(v) {
			return ErrIdentityLeak{Surface: surface}
		}
	}
	return nil
}

// dropIdentity removes identity keys from one attribute map and returns the person's raw address
// when this map carried it. Account identifiers are dropped with the address: user.account_uuid
// and user.account_id are not salted and can be looked up in the Anthropic console, which would
// make the pseudonym decorative; user.id is a per-install device ID no cardo-flash question
// needs. host.name is dropped because laptop hostnames are routinely the owner's name, and vcs.*
// because a repository URL is a path, and paths are never stored.
func dropIdentity(attrs map[string]any) (found string) {
	for k, v := range attrs {
		lower := strings.ToLower(k)
		switch {
		case strings.Contains(lower, "email"):
			if lower == strings.ToLower(userAttrEmail) {
				if s, ok := v.(string); ok {
					found = s
				}
			}
			delete(attrs, k)
		case accountIDKey.MatchString(lower):
			delete(attrs, k)
		case lower == "host.name":
			delete(attrs, k)
		case vcsKey.MatchString(lower):
			delete(attrs, k)
		case repoKey.MatchString(lower):
			delete(attrs, k)
		case lower == "user.pseudonym":
			delete(attrs, k) // computed here, never accepted from the wire
		case contentKey.MatchString(lower):
			delete(attrs, k)
		}
	}
	return found
}

var (
	accountIDKey = regexp.MustCompile(`^user\.(account_uuid|account_id|id|groups)$`)
	vcsKey       = regexp.MustCompile(`^vcs\.`)
	repoKey      = regexp.MustCompile(`^cardo\.repo(\.class)?$`)
	// contentKey mirrors the collector's transform/otel_content denylist: Claude Code redacts
	// content at source and the bundle pins every OTEL_LOG_* flag to 0, so none of these should
	// ever arrive. This is the second lock, for the machine where someone set a flag the bundle
	// did not reach.
	contentKey = regexp.MustCompile(`^(prompt|response|tool_parameters|tool_input|error|body|body_ref|managed_settings|workspace\.host_paths)$`)
)

// values collects every string a map still carries, recursively, for the tripwire.
func values(m map[string]any) []string {
	out := make([]string, 0, len(m))
	flatValues(m, &out)
	return out
}

func flatValues(m map[string]any, out *[]string) {
	for _, v := range m {
		switch t := v.(type) {
		case string:
			*out = append(*out, t)
		case map[string]any:
			flatValues(t, out)
		case []any:
			for _, e := range t {
				if s, ok := e.(string); ok {
					*out = append(*out, s)
				}
			}
		}
	}
}
