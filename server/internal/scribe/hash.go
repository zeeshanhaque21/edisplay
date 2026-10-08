package scribe

import (
	"crypto/sha256"
	"encoding/base32"
)

// sha256Sum returns the SHA-256 digest of s.
func sha256Sum(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

// base32hex encodes b with RFC 4648 base32hex (no padding), whose alphabet is
// 0-9a-v. That is exactly Google's caller-supplied event id alphabet, so a
// derived id passes the provider's own id validation.
func base32hex(b []byte) string {
	enc := base32.HexEncoding.WithPadding(base32.NoPadding)
	return lowerASCII(enc.EncodeToString(b))
}

// lowerASCII lowercases the A-Z range without allocating a strings.Builder.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}
