package crypto

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func key(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func mustSealer(t *testing.T, k []byte) *Sealer {
	t.Helper()
	s, err := NewSealer(k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRoundTrip(t *testing.T) {
	s := mustSealer(t, key(1))
	for _, pt := range [][]byte{{}, []byte("x"), []byte("GOCSPX-secret-value"), bytes.Repeat([]byte("a"), 4096)} {
		sealed, err := s.Seal(pt, []byte("google.client_secret"))
		if err != nil {
			t.Fatal(err)
		}
		if len(sealed) != minSealed+len(pt) || sealed[0] != Version1 {
			t.Fatalf("bad layout len=%d v=%d", len(sealed), sealed[0])
		}
		if len(pt) > 3 && bytes.Contains(sealed, pt) {
			t.Fatal("plaintext visible in sealed value")
		}
		got, err := s.Open(sealed, []byte("google.client_secret"))
		if err != nil || !bytes.Equal(got, pt) {
			t.Fatalf("open: %v %q", err, got)
		}
	}
}

func TestNonceIsRandom(t *testing.T) {
	s := mustSealer(t, key(1))
	a, _ := s.Seal([]byte("same"), nil)
	b, _ := s.Seal([]byte("same"), nil)
	if bytes.Equal(a, b) {
		t.Fatal("two seals of the same plaintext are identical")
	}
}

func TestTamperDetection(t *testing.T) {
	s := mustSealer(t, key(1))
	sealed, _ := s.Seal([]byte("secret"), []byte("k"))
	for i := 1; i < len(sealed); i++ { // every byte after the version
		c := bytes.Clone(sealed)
		c[i] ^= 0x01
		if _, err := s.Open(c, []byte("k")); !errors.Is(err, ErrDecrypt) {
			t.Fatalf("byte %d flipped: err=%v", i, err)
		}
	}
	if _, err := s.Open(sealed[:len(sealed)-1], []byte("k")); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("truncated: %v", err)
	}
	if _, err := s.Open(sealed[:minSealed-1], []byte("k")); !errors.Is(err, ErrMalformed) {
		t.Fatalf("short: %v", err)
	}
	if _, err := s.Open(nil, nil); !errors.Is(err, ErrMalformed) {
		t.Fatalf("nil: %v", err)
	}
}

func TestWrongAAD(t *testing.T) {
	s := mustSealer(t, key(1))
	sealed, _ := s.Seal([]byte("secret"), []byte("ai.api_key"))
	if _, err := s.Open(sealed, []byte("google.client_secret")); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong aad: %v", err)
	}
	if _, err := s.Open(sealed, nil); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("nil aad: %v", err)
	}
}

func TestWrongKey(t *testing.T) {
	sealed, _ := mustSealer(t, key(1)).Seal([]byte("secret"), []byte("k"))
	if _, err := mustSealer(t, key(2)).Open(sealed, []byte("k")); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong key: %v", err)
	}
}

func TestVersionByte(t *testing.T) {
	s := mustSealer(t, key(1))
	sealed, _ := s.Seal([]byte("secret"), []byte("k"))
	for _, v := range []byte{0, 2, 0xff} {
		c := bytes.Clone(sealed)
		c[0] = v
		if _, err := s.Open(c, []byte("k")); !errors.Is(err, ErrUnsupportedVersion) {
			t.Fatalf("version %d: %v", v, err)
		}
	}
}

func TestInvalidKey(t *testing.T) {
	for _, n := range []int{0, 16, 24, 31, 33} {
		if _, err := NewSealer(make([]byte, n)); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("len %d: %v", n, err)
		}
	}
}

func TestSealerRedacted(t *testing.T) {
	s := mustSealer(t, key(0x41))
	for _, f := range []string{"%v", "%+v", "%#v", "%s"} {
		if out := fmt.Sprintf(f, s); !strings.Contains(out, "redacted") {
			t.Fatalf("%s → %q", f, out)
		}
	}
}

func TestTokens(t *testing.T) {
	a, b := RandomToken(32), RandomToken(32)
	if a == b || len(a) != 43 || strings.ContainsAny(a, "+/=") {
		t.Fatalf("tokens %q %q", a, b)
	}
	h := HashToken("abc")
	if h != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("hash %s", h)
	}
	if !Equal("abc", "abc") || Equal("abc", "abd") || Equal("abc", "ab") || Equal("", "a") {
		t.Fatal("Equal")
	}
}
