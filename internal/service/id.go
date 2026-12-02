package service

import (
	"crypto/rand"
	"encoding/hex"
)

// newID returns a short random hex id, good enough as a primary key
// for this project's scale.
func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
