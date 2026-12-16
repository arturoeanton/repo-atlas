package jobs

import (
	"crypto/sha256"
	"encoding/hex"
	"hash"
)

type hasher struct{ h hash.Hash }

func newHasher() *hasher       { return &hasher{sha256.New()} }
func (h *hasher) add(s string) { h.h.Write([]byte(s)); h.h.Write([]byte{0}) }
func (h *hasher) sum() string  { return hex.EncodeToString(h.h.Sum(nil)) }
