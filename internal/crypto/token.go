package crypto

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
)

// RandomToken returns nBytes of crypto/rand entropy, base64url-encoded without
// padding (safe for cookies, headers and URLs).
func RandomToken(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b) // never fails since Go 1.24 (crashes instead)
	return base64.RawURLEncoding.EncodeToString(b)
}

// HashToken returns hex(sha256(token)); used as the stored id of a session so
// the raw token only ever lives in the cookie.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Equal compares two strings in constant time (for the length of the inputs).
func Equal(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
