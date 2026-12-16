package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
)

// Sealer encrypts secrets (GitHub tokens) with AES-256-GCM.
//
// Format v2 (current): "ra2:" || nonce(12, random) || ciphertext+tag. The
// key is derived from APP_SECRET_KEY with HKDF-SHA256 (never the raw bytes)
// and the ciphertext is bound to its owner through the AAD
// ("repoatlas/github-token/v2|<subject>", subject = TokenSubject): a sealed
// token copied into another user's row does not open. The prefix leaves room
// for future formats; `api rotate-key` re-seals every token with the current
// key and format.
//
// Format v1 (legacy, read only): nonce || ciphertext, key = the 32 hex/base64
// bytes of APP_SECRET_KEY or SHA-256 of a passphrase, no AAD.
type Sealer struct {
	keys   []cipher.AEAD // v2: current key first, then APP_SECRET_KEY_PREVIOUS
	legacy []cipher.AEAD // v1, same order
}

var v2Prefix = []byte("ra2:")

const (
	hkdfSalt = "repoatlas/app-secret-key"
	hkdfInfo = "repoatlas/github-token/v2"
	aadBase  = "repoatlas/github-token/v2|"
)

// TokenSubject is the owner a GitHub token is sealed for: the immutable
// GitHub id of the user (known before the users row exists).
func TokenSubject(githubID int64) string { return "github:" + strconv.FormatInt(githubID, 10) }

// NewSealer builds a sealer from APP_SECRET_KEY; previous keys (rotation)
// are only used to open.
func NewSealer(key string, previous ...string) (*Sealer, error) {
	if key == "" {
		return nil, errors.New("APP_SECRET_KEY no está definida")
	}
	s := &Sealer{}
	for _, k := range append([]string{key}, previous...) {
		if k == "" {
			continue
		}
		master := masterKey(k)
		dk, err := hkdf.Key(sha256.New, master, []byte(hkdfSalt), hkdfInfo, 32)
		if err != nil {
			return nil, err
		}
		a, err := gcm(dk)
		if err != nil {
			return nil, err
		}
		l, err := gcm(legacyKey(k))
		if err != nil {
			return nil, err
		}
		s.keys = append(s.keys, a)
		s.legacy = append(s.legacy, l)
	}
	return s, nil
}

// masterKey is the input keying material: 32 bytes given as hex or base64,
// otherwise the passphrase bytes (HKDF extracts from them).
func masterKey(key string) []byte {
	if b, err := hex.DecodeString(key); err == nil && len(b) == 32 {
		return b
	}
	if b, err := base64.StdEncoding.DecodeString(key); err == nil && len(b) == 32 {
		return b
	}
	return []byte(key)
}

func legacyKey(key string) []byte {
	if b, err := hex.DecodeString(key); err == nil && len(b) == 32 {
		return b
	}
	if b, err := base64.StdEncoding.DecodeString(key); err == nil && len(b) == 32 {
		return b
	}
	sum := sha256.Sum256([]byte(key))
	return sum[:]
}

func gcm(k []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func aad(subject string) []byte { return []byte(aadBase + subject) }

// Seal encrypts plaintext for subject with the current key (format v2).
func (s *Sealer) Seal(subject, plaintext string) ([]byte, error) {
	if subject == "" {
		return nil, errors.New("falta el dueño del secreto")
	}
	a := s.keys[0]
	out := make([]byte, len(v2Prefix)+a.NonceSize(), len(v2Prefix)+a.NonceSize()+len(plaintext)+a.Overhead())
	copy(out, v2Prefix)
	nonce := out[len(v2Prefix):]
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	pt := []byte(plaintext)
	out = a.Seal(out, nonce, pt, aad(subject))
	clear(pt)
	return out, nil
}

// ErrUnsealable means no configured key opens the secret (APP_SECRET_KEY
// changed without APP_SECRET_KEY_PREVIOUS, the row was tampered with, or the
// ciphertext belongs to another user).
var ErrUnsealable = errors.New("no se pudo descifrar el secreto (¿cambió APP_SECRET_KEY?)")

// Open decrypts what Seal produced for subject (or a legacy v1 secret).
func (s *Sealer) Open(subject string, sealed []byte) (string, error) {
	pt, _, err := s.open(subject, sealed)
	return pt, err
}

// Current reports whether sealed is in the current format and key (no
// rotation needed).
func (s *Sealer) Current(subject string, sealed []byte) bool {
	_, cur, err := s.open(subject, sealed)
	return err == nil && cur
}

func (s *Sealer) open(subject string, sealed []byte) (string, bool, error) {
	if bytes.HasPrefix(sealed, v2Prefix) {
		body := sealed[len(v2Prefix):]
		for i, a := range s.keys {
			n := a.NonceSize()
			if len(body) < n+a.Overhead() {
				break
			}
			if out, err := a.Open(nil, body[:n], body[n:], aad(subject)); err == nil {
				return string(out), i == 0, nil
			}
		}
		// A legacy nonce may start with "ra2:" by chance (2^-32): fall through.
	}
	for _, a := range s.legacy {
		n := a.NonceSize()
		if len(sealed) < n+a.Overhead() {
			return "", false, fmt.Errorf("secreto cifrado inválido")
		}
		if out, err := a.Open(nil, sealed[:n], sealed[n:], nil); err == nil {
			return string(out), false, nil
		}
	}
	return "", false, ErrUnsealable
}
