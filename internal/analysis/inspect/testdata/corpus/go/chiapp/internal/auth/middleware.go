package auth

import (
	"crypto/subtle"
	"net/http"
	"os"
	"strings"
)

// RequireSession rejects requests without the service bearer token.
func RequireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !valid(tok) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func valid(tok string) bool {
	want := os.Getenv("API_TOKEN")
	return tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(want)) == 1
}
