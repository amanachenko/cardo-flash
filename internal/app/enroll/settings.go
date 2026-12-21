package enroll

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Owner is one cardo-flash server whose entries in settings.json are ours to replace or remove:
// a hook carrying its server id, or (from an enrollment before hooks carried one) a hook at its
// exact /v1/hooks address. Another tool's hook is never ours, even at a path that looks alike.
type Owner struct {
	ServerURL string
	ServerID  string
}

// EnvChange is one env key enroll changed in settings.json. Wrote is a hash of the value it
// wrote (empty when it removed the key instead); Before is the value the key held, or nil when
// the key was absent. --remove puts Before back only while the key still holds what enroll
// wrote, so a value the developer changed since is theirs and stays.
type EnvChange struct {
	Wrote  string          `json:"wrote,omitempty"`
	Before json.RawMessage `json:"before,omitempty"`
}

// SettingsTarget is what one enrollment writes: the server, its id and ingest token, the servers
// whose entries it may replace (this one, and the one a previous enrollment bound), the record of
// what that previous enrollment changed, and whether to replace another tool's telemetry.
//
// Legacy marks a previous enrollment that kept no record (one from before the record existed):
// only then is a value taken as ours because it is exactly what an owner's enrollment writes. On
// a first enrollment a value that merely matches ours belongs to the developer.
type SettingsTarget struct {
	ServerURL   string
	ServerID    string
	IngestToken string
	Owners      []Owner
	Prior       map[string]EnvChange
	Legacy      bool
	ReplaceOTel bool
	// First marks a machine with no binding yet: the settings file as it is now is all the
	// developer's own, and only then is it backed up. On any later enrollment the file already
	// holds our entries and the ingest token, and a copy of it is no backup of their settings.
	First bool
}

// ErrOtherTelemetry is the refusal to point Claude Code away from a telemetry endpoint another
// tool set: enroll stops and says how to replace it on purpose (--replace-otel).
var ErrOtherTelemetry = errors.New("this machine's Claude Code already sends telemetry elsewhere")

// OtherTelemetryError names the key and the value enroll would have replaced.
type OtherTelemetryError struct {
	Key   string
	Value string
}

func (e *OtherTelemetryError) Error() string {
	return fmt.Sprintf("%s: %s is set to %s in your Claude Code settings; nothing was written. Run enroll again with --replace-otel to send telemetry to this server instead; --remove puts the old value back", ErrOtherTelemetry, e.Key, e.Value)
}

func (e *OtherTelemetryError) Unwrap() error { return ErrOtherTelemetry }

// ErrPlainHTTP is the refusal to enroll over plain http to another machine: the enrollment
// carries the person's email and the hooks carry the ingest token, so they travel over https
// unless the server is this same machine.
var ErrPlainHTTP = errors.New("the server address is plain http")

// CheckServerURL accepts an https address, or an http one only on this machine (127.0.0.1, ::1,
// localhost). Anything else is refused before a byte is sent or written.
func CheckServerURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return fmt.Errorf("the server address %q is not a URL like https://cardo.example.com", raw)
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		if IsLoopback(u.Hostname()) {
			return nil
		}
		return fmt.Errorf("%w: %s would carry your email and the ingest token unencrypted; ask the owner for the server's https address", ErrPlainHTTP, raw)
	}
	return fmt.Errorf("the server address %q must start with https://", raw)
}

// CheckPublicURL accepts the shape of a public address: http or https, a host, nothing else - no
// path, query, user or fragment, and none of the characters a shell or a page would read as code.
// The address goes into every invite, page link and enroll script, so one that is not plainly an
// address is refused when it is set. Empty is allowed: it means "use the request's address".
// Whether plain http is acceptable is CheckServerURL's question, asked where it matters.
func CheckPublicURL(raw string) error {
	v := strings.TrimRight(strings.TrimSpace(raw), "/")
	if v == "" {
		return nil
	}
	bad := fmt.Errorf("the public address %q must look like https://cardo.example.com: a scheme and a host, nothing else", raw)
	if strings.ContainsAny(v, "'\"`$\\ <>{}|^") || strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return bad
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return bad
	}
	return nil
}

// IsLoopback reports whether host is this machine as the scripts name it: exactly 127.0.0.1,
// ::1 or localhost. enroll.sh and install.sh accept plain http to these three and no other, so
// the binary accepts the same set: an address the script refuses is never one enroll takes, and
// the other way round (127.0.0.2 or LOCALHOST are refused by both).
func IsLoopback(host string) bool {
	switch host {
	case "127.0.0.1", "::1", "localhost":
		return true
	}
	return false
}
