// Package brackets finds the bracket that closes another one in source text
// (string aware) in amortized linear time.
//
// The detectors call "find the closing bracket" once per regex match. A
// naive scan is O(distance), so a hostile file with thousands of unclosed
// "db.Query(" makes every call scan to the end of the file: quadratic, tens
// of seconds per 512 KB file. Here one scan answers every bracket it walks
// through (they share the scan's string state), and the answers are cached
// for the string, so repeated queries are O(1).
package brackets

import (
	"sync"
	"unsafe"
)

// Mode selects the scanning rules (they match the detectors' historical
// implementations exactly).
type Mode int

const (
	// AnyKind counts (), [] and {} together; reaching depth 0 on a closer
	// of another kind is a mismatch (-1). A backslash escapes inside "" and
	// '' but not inside “ (Go raw strings, JS templates).
	AnyKind Mode = iota
	// SameKind counts only the bracket kind of the opener; a backslash
	// escapes inside any quote.
	SameKind
)

const (
	unknown = -2
	// cacheSize strings are remembered (the detectors work file by file).
	cacheSize = 8
)

type entry struct {
	s       string // keeps the string alive: its address is the key
	mode    Mode
	queries int
	ans     []int32 // per position: closer index, -1, or unknown
}

var (
	mu    sync.Mutex
	cache []*entry
)

func same(a, b string) bool {
	return len(a) == len(b) && unsafe.StringData(a) == unsafe.StringData(b)
}

func lookup(s string, mode Mode) *entry {
	for _, e := range cache {
		if e.mode == mode && same(e.s, s) {
			return e
		}
	}
	e := &entry{s: s, mode: mode}
	if len(cache) >= cacheSize {
		copy(cache, cache[1:])
		cache = cache[:cacheSize-1]
	}
	cache = append(cache, e)
	return e
}

func closer(o byte) byte {
	switch o {
	case '(':
		return ')'
	case '[':
		return ']'
	case '{':
		return '}'
	}
	return 0
}

// Close returns the index of the bracket closing s[open], or -1.
func Close(s string, open int, mode Mode) int {
	if open < 0 || open >= len(s) || closer(s[open]) == 0 {
		return -1
	}
	mu.Lock()
	defer mu.Unlock()
	e := lookup(s, mode)
	e.queries++
	if e.queries == 1 && len(s) > 1<<12 {
		// First query on a big string: no table yet (most strings are
		// queried once); a plain scan answers it.
		return scan(s, open, mode, nil)
	}
	if e.ans == nil {
		e.ans = make([]int32, len(s))
		for i := range e.ans {
			e.ans[i] = unknown
		}
	}
	if a := e.ans[open]; a != unknown {
		return int(a)
	}
	return scan(s, open, mode, e.ans)
}

// scan walks from open like the original detectors did and, if ans is not
// nil, records the answer of every opener it passes outside quotes: from
// that opener on, its own scan would be identical to this one.
func scan(s string, open int, mode Mode, ans []int32) int {
	var stack [3][]int32 // SameKind: one stack per kind; AnyKind uses [0]
	kind := func(c byte) int {
		if mode == AnyKind {
			return 0
		}
		switch c {
		case '(', ')':
			return 0
		case '[', ']':
			return 1
		}
		return 2
	}
	result := -1
	var quote byte
	i := open
	for ; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && (mode == SameKind || quote != '`') {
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
			k := kind(c)
			stack[k] = append(stack[k], int32(i))
		case ')', ']', '}':
			k := kind(c)
			if len(stack[k]) == 0 {
				continue // closes something opened before open
			}
			b := stack[k][len(stack[k])-1]
			stack[k] = stack[k][:len(stack[k])-1]
			r := int32(i)
			if mode == AnyKind && closer(s[b]) != c {
				r = -1
			}
			if ans != nil {
				ans[b] = r
			}
			if int(b) == open {
				result = int(r)
				return result
			}
		}
	}
	// End of text: whatever is still open never closes.
	if ans != nil {
		for k := range stack {
			for _, b := range stack[k] {
				ans[b] = -1
			}
		}
	}
	return result
}
