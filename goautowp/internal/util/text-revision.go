package util

import (
	"crypto/sha256"
	"encoding/hex"
)

// TextRevision identifies the exact UTF-8 value seen before an edit.
func TextRevision(text string) string {
	sum := sha256.Sum256([]byte(text))

	return hex.EncodeToString(sum[:])
}
