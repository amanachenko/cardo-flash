// Package platform holds the runtime-environment pieces the binary builds on: identifier
// generation, secret-file permissions, config.json, and the service-manager integration (ARCH.md:
// "internal/platform — config, clock, ids"). Nothing here knows about HTTP, SQL or the entity
// model; the package changes when the runtime environment changes.
package platform

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

// RandomHex returns n random bytes as a lowercase hex string. Every generated identifier in
// cardo-flash (server_id, salt, tokens) comes through here so there is one place to audit.
func RandomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("read %d random bytes: %w", n, err)
	}
	return hex.EncodeToString(b), nil
}
