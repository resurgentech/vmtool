// Package tokenhash hashes and checks bearer tokens. It imports nothing from
// vmtool, so a command that must stay libvirt-free (vmtool-store) can use it;
// internal/config re-exports Hash and Check for vmtool's own callers.
package tokenhash

import (
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"regexp"
)

var (
	hashRE    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	hash512RE = regexp.MustCompile(`^[0-9a-f]{128}$`)
)

// Hash returns the lowercase hex SHA-256 of token.
func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Hash512 returns the lowercase hex SHA-512 of token. Bearer checks use this.
func Hash512(token string) string {
	sum := sha512.Sum512([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Valid reports whether s is a SHA-256 in lowercase hex (64 characters).
func Valid(s string) bool { return hashRE.MatchString(s) }

// Valid512 reports whether s is a SHA-512 in lowercase hex (128 characters).
func Valid512(s string) bool { return hash512RE.MatchString(s) }

// Check reports whether token's SHA-512 is hashHex, in constant time.
// hashHex must be 128 lowercase hex characters. A SHA-256 hex string does not match.
func Check(token, hashHex string) bool {
	if token == "" || !Valid512(hashHex) {
		return false
	}
	want, err := hex.DecodeString(hashHex)
	if err != nil || len(want) != sha512.Size {
		return false
	}
	got := sha512.Sum512([]byte(token))
	return subtle.ConstantTimeCompare(got[:], want) == 1
}
