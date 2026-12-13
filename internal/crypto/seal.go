// Package crypto seals secrets at rest (AES-256-GCM) and provides the small
// token helpers used by sessions and CSRF.
//
// Sealed format: 1 version byte ‖ 12-byte random nonce ‖ ciphertext+tag.
// The version byte is also bound into the GCM additional data, so it cannot
// be altered without detection. Callers pass row-specific AAD (setting key,
// user id) so a sealed value cannot be moved to another row.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"log/slog"
)

// Version1 is the only sealed format currently produced.
const Version1 byte = 1

const (
	keySize   = 32
	nonceSize = 12
	tagSize   = 16
	minSealed = 1 + nonceSize + tagSize
)

var (
	// ErrInvalidKey is returned when the key is not 32 bytes.
	ErrInvalidKey = errors.New("crypto: key must be 32 bytes")
	// ErrMalformed is returned for input too short to be a sealed value.
	ErrMalformed = errors.New("crypto: malformed sealed value")
	// ErrUnsupportedVersion is returned for an unknown version byte.
	ErrUnsupportedVersion = errors.New("crypto: unsupported sealed version")
	// ErrDecrypt is returned when authentication fails (tampering, wrong key or wrong AAD).
	ErrDecrypt = errors.New("crypto: decryption failed")
)

// Sealer encrypts and authenticates small secrets with AES-256-GCM. It is safe
// for concurrent use.
type Sealer struct {
	aead cipher.AEAD
}

// NewSealer builds a Sealer from a 32-byte key (config.Config.EncryptionKey).
func NewSealer(key []byte) (*Sealer, error) {
	if len(key) != keySize {
		return nil, ErrInvalidKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead: aead}, nil
}

// Seal encrypts plaintext bound to aad.
func (s *Sealer) Seal(plaintext, aad []byte) ([]byte, error) {
	out := make([]byte, 1+nonceSize, minSealed+len(plaintext))
	out[0] = Version1
	if _, err := rand.Read(out[1 : 1+nonceSize]); err != nil {
		return nil, err
	}
	return s.aead.Seal(out, out[1:1+nonceSize], plaintext, additional(Version1, aad)), nil
}

// Open decrypts a value produced by Seal with the same aad.
func (s *Sealer) Open(sealed, aad []byte) ([]byte, error) {
	if len(sealed) < minSealed {
		return nil, ErrMalformed
	}
	if sealed[0] != Version1 {
		return nil, ErrUnsupportedVersion
	}
	nonce, ct := sealed[1:1+nonceSize], sealed[1+nonceSize:]
	pt, err := s.aead.Open(nil, nonce, ct, additional(sealed[0], aad))
	if err != nil {
		return nil, ErrDecrypt
	}
	return pt, nil
}

// String never reveals key material.
func (s *Sealer) String() string { return "crypto.Sealer{redacted}" }

// GoString never reveals key material.
func (s *Sealer) GoString() string { return s.String() }

// LogValue never reveals key material.
func (s *Sealer) LogValue() slog.Value { return slog.StringValue("[redacted]") }

func additional(version byte, aad []byte) []byte {
	b := make([]byte, 0, 1+len(aad))
	b = append(b, version)
	return append(b, aad...)
}
