//go:build windows

package platform

import "os"

// RestrictFile on Windows exists so the binary builds for local development and demos. A
// Windows server stays a non-goal (SPEC.md): os.Chmod only toggles the read-only bit here, and
// the file keeps the ACL of the folder it is written to (the user's profile by default).
func RestrictFile(path string) error {
	return os.Chmod(path, 0o600)
}
