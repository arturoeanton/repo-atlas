package jobs

import (
	"encoding/base64"
	"strings"
	"testing"
)

// Errors and stage details stored in analyses (and returned to river) never
// carry the user's token, raw or as git's Basic header, nor secret shapes.
func TestProgressCleanHidesToken(t *testing.T) {
	tok := "gho_0123456789abcdefghijABCDEFGHIJ012345"
	p := &progress{token: tok}
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + tok))
	msg := p.clean("git clone falló: Authorization: Basic " + basic + " https://x:" + tok + "@github.com/a/b; AKIAQWERTYUIOPASDFGH")
	for _, s := range []string{tok, basic, "AKIAQWERTYUIOPASDFGH"} {
		if strings.Contains(msg, s) {
			t.Errorf("stored error leaks %q: %s", s, msg)
		}
	}
	// Without a token (demo), secret shapes are still masked.
	if got := (&progress{}).clean("ghp_0123456789abcdefghijABCDEFGHIJ012345"); strings.Contains(got, "ghp_0123") {
		t.Error(got)
	}
}
