package brackets

import (
	"math/rand"
	"strings"
	"testing"
	"time"
)

// refAny is inspect's historical matchClose.
func refAny(s string, open int) int {
	if open >= len(s) {
		return -1
	}
	pairs := map[byte]byte{'(': ')', '[': ']', '{': '}'}
	want := pairs[s[open]]
	if want == 0 {
		return -1
	}
	depth := 0
	var quote byte
	for i := open; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && quote != '`' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				if c != want {
					return -1
				}
				return i
			}
		}
	}
	return -1
}

// refSame is datamodel's historical matchClose.
func refSame(s string, open int) int {
	if open < 0 || open >= len(s) {
		return -1
	}
	o := s[open]
	var c byte
	switch o {
	case '(':
		c = ')'
	case '{':
		c = '}'
	case '[':
		c = ']'
	default:
		return -1
	}
	depth := 0
	var quote byte
	for i := open; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			switch ch {
			case '\\':
				i++
			case quote:
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'', '`':
			quote = ch
		case o:
			depth++
		case c:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// Same answers as the historical implementations, in any query order, on
// random bracket/quote soup (big enough to use the cached table).
func TestEquivalence(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	alphabet := "()[]{}\"'`\\ab\n"
	for iter := 0; iter < 300; iter++ {
		n := 1 + rng.Intn(6000)
		b := make([]byte, n)
		for i := range b {
			b[i] = alphabet[rng.Intn(len(alphabet))]
		}
		s := string(b)
		order := rng.Perm(n)
		if iter%2 == 0 {
			for i := range order {
				order[i] = i
			}
		}
		for _, i := range order {
			if got, want := Close(s, i, AnyKind), refAny(s, i); got != want {
				t.Fatalf("AnyKind iter %d pos %d: got %d want %d", iter, i, got, want)
			}
			if got, want := Close(s, i, SameKind), refSame(s, i); got != want {
				t.Fatalf("SameKind iter %d pos %d: got %d want %d", iter, i, got, want)
			}
		}
	}
}

// Thousands of unclosed calls: linear, not quadratic.
func TestUnclosedIsLinear(t *testing.T) {
	s := strings.Repeat("db.Query(\n", 50000)
	start := time.Now()
	for i := 0; i < len(s); i++ {
		if s[i] == '(' {
			if Close(s, i, AnyKind) != -1 || Close(s, i, SameKind) != -1 {
				t.Fatal("unclosed")
			}
		}
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("too slow: %s", d)
	}
}
