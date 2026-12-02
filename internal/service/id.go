package service

import (
	"crypto/rand"
	"encoding/hex"
)

// newID returns a short random hex id, good enough as a primary key
// for this project's scale. The error is propagated (rather than
// ignored) because a silent failure here could otherwise produce a
// predictable or repeated id.
func newID(prefix string) (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b), nil
}
