//go:build !windows

package platform

import "os"

// RestrictFile makes a secrets file readable only by its owner (0600). Copied from
// Cardo's internal/launcher/securefile_unix.go; the Windows variant is deliberately not taken —
// a Windows server is a non-goal (SPEC.md). init, enroll and service call it for every secret
// file: the salt, the config with the admin and ingest tokens, and the developer's client.json.
func RestrictFile(path string) error {
	return os.Chmod(path, 0o600)
}
