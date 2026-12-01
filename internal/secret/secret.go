// Package secret makes and stores bearer secrets: session tokens. Only a
// secret's hash is ever stored.
package secret

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
)

// New is a random secret of n bytes, hex-encoded, after prefix.
func New(prefix string, n int) (string, error) {
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(raw), nil
}

// Hash is the stored form of a secret: its SHA-256, hex-encoded.
func Hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
