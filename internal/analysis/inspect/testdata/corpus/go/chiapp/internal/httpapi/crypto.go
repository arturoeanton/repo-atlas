package httpapi

import (
	"crypto/md5"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/rand"
	"time"
)

// etag is a cache validator, not a security boundary.
func etag(body []byte) string {
	sum := md5.Sum(body)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

// cacheKey shortens long query strings for the in-memory cache.
func cacheKey(query string) string {
	return fmt.Sprintf("%x", sha1.Sum([]byte(query)))
}

// websocketAccept is mandated by RFC 6455 (SHA-1 of the key and the GUID).
func websocketAccept(key string) string {
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(h[:])
}

// hashPassword stores the password digest.
func hashPassword(pw string) string {
	sum := md5.Sum([]byte(pw)) // want: weak-hash
	return hex.EncodeToString(sum[:])
}

// backoff adds jitter between retries.
func backoff(attempt int) time.Duration {
	jitter := time.Duration(rand.Intn(250)) * time.Millisecond
	return time.Duration(attempt)*time.Second + jitter
}

// newResetToken is mailed to the user to reset the password.
func newResetToken() string {
	return fmt.Sprintf("%06d", rand.Intn(1000000)) // want: insecure-random
}
