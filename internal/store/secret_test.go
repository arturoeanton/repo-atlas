package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"testing"
)

func TestSealerRoundTrip(t *testing.T) {
	s, err := NewSealer("una clave de prueba")
	if err != nil {
		t.Fatal(err)
	}
	sub := TokenSubject(42)
	sealed, err := s.Seal(sub, "ghp_secret")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("ghp_secret")) {
		t.Fatal("token stored in plain text")
	}
	if !bytes.HasPrefix(sealed, []byte("ra2:")) {
		t.Fatalf("missing version prefix: %q", sealed[:4])
	}
	if len(sealed) != 4+12+len("ghp_secret")+16 {
		t.Fatalf("unexpected layout: %d bytes", len(sealed))
	}
	got, err := s.Open(sub, sealed)
	if err != nil || got != "ghp_secret" {
		t.Fatalf("got %q, %v", got, err)
	}
	if !s.Current(sub, sealed) {
		t.Fatal("fresh seal must be current")
	}
	other, _ := NewSealer("otra clave")
	if _, err := other.Open(sub, sealed); err == nil {
		t.Fatal("opened with a different key")
	}
	// Random nonce: two seals of the same token differ.
	again, _ := s.Seal(sub, "ghp_secret")
	if bytes.Equal(sealed, again) {
		t.Fatal("nonce reused")
	}
}

// A ciphertext is bound to its owner: copying user A's token_enc into user
// B's row does not give B (or a job created by B) A's token.
func TestSealerBindsOwner(t *testing.T) {
	s, _ := NewSealer("una clave de prueba")
	sealed, _ := s.Seal(TokenSubject(1), "ghp_of_user_1")
	if _, err := s.Open(TokenSubject(2), sealed); err == nil {
		t.Fatal("ciphertext swapped between users opened")
	}
	if _, err := s.Seal("", "x"); err == nil {
		t.Fatal("seal without owner accepted")
	}
}

// The AES key is derived with HKDF, not the raw APP_SECRET_KEY bytes.
func TestSealerDerivesKey(t *testing.T) {
	key := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	s, _ := NewSealer(key)
	sealed, _ := s.Seal(TokenSubject(7), "ghp_x")
	raw := legacyKey(key)
	block, _ := aes.NewCipher(raw)
	a, _ := cipher.NewGCM(block)
	body := sealed[4:]
	if _, err := a.Open(nil, body[:12], body[12:], aad(TokenSubject(7))); err == nil {
		t.Fatal("v2 used the raw key bytes")
	}
}

// Tokens sealed before v2 (nonce||ct, raw/sha256 key, no AAD) still open
// and are reported as needing rotation; a previous key also opens.
func TestSealerLegacyAndRotation(t *testing.T) {
	pass := "clave vieja de prueba"
	sum := sha256.Sum256([]byte(pass))
	block, _ := aes.NewCipher(sum[:])
	a, _ := cipher.NewGCM(block)
	nonce := make([]byte, 12)
	_, _ = rand.Read(nonce)
	legacy := a.Seal(nonce, nonce, []byte("ghp_legacy"), nil)

	old, _ := NewSealer(pass)
	if got, err := old.Open(TokenSubject(9), legacy); err != nil || got != "ghp_legacy" {
		t.Fatalf("legacy: %q %v", got, err)
	}
	if old.Current(TokenSubject(9), legacy) {
		t.Fatal("legacy reported as current")
	}
	v2old, _ := old.Seal(TokenSubject(9), "ghp_v2_old")

	rot, err := NewSealer("clave nueva de prueba", pass)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range [][]byte{legacy, v2old} {
		pt, err := rot.Open(TokenSubject(9), c)
		if err != nil {
			t.Fatalf("rotation sealer cannot open: %v", err)
		}
		if rot.Current(TokenSubject(9), c) {
			t.Fatal("old-key secret reported as current")
		}
		re, _ := rot.Seal(TokenSubject(9), pt)
		if !rot.Current(TokenSubject(9), re) {
			t.Fatal("re-sealed secret not current")
		}
		fresh, _ := NewSealer("clave nueva de prueba")
		if _, err := fresh.Open(TokenSubject(9), re); err != nil {
			t.Fatal("re-sealed secret needs the old key")
		}
	}
}
