package people

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode"
)

// identities merges git authors into people. A person is identified by the
// GitHub login of a noreply address, else by the normalized name; two names
// that share an email are the same person. Emails stay in this struct only
// while the history is read and are never stored.
type identities struct {
	byEmail map[string]string // email -> key
	byName  map[string]string // normalized name -> key
	parent  map[string]string // union-find over keys
	names   map[string]map[string]int
	logins  map[string]string // key -> login (from noreply)
	ids     map[string]int64  // key -> numeric GitHub id (from noreply)
	bots    map[string]bool
}

func newIdentities() *identities {
	return &identities{byEmail: map[string]string{}, byName: map[string]string{}, parent: map[string]string{},
		names: map[string]map[string]int{}, logins: map[string]string{}, ids: map[string]int64{}, bots: map[string]bool{}}
}

var noreplyRe = regexp.MustCompile(`^(?:(\d+)\+)?([A-Za-z0-9](?:[A-Za-z0-9-]{0,38}))@users\.noreply\.github\.com$`)

// NoreplyLogin returns the GitHub login (and numeric id, 0 if absent) of a
// noreply address.
func NoreplyLogin(email string) (string, int64) {
	m := noreplyRe.FindStringSubmatch(strings.ToLower(strings.TrimSpace(email)))
	if m == nil {
		return "", 0
	}
	var id int64
	for _, c := range m[1] {
		id = id*10 + int64(c-'0')
		if id > 1<<40 {
			id = 0
			break
		}
	}
	return m[2], id
}

func normName(n string) string {
	n = strings.ToLower(strings.TrimSpace(n))
	return strings.Join(strings.Fields(n), " ")
}

var botRe = regexp.MustCompile(`(?i)(\[bot\]$|^dependabot|^renovate|^github-actions|^snyk-bot|^greenkeeper|^pre-commit-ci|^mergify|^allcontributors)`)

// IsBot reports whether an author name or login is an automation account.
func IsBot(name string) bool { return botRe.MatchString(strings.TrimSpace(name)) }

func (x *identities) find(k string) string {
	for x.parent[k] != "" && x.parent[k] != k {
		k = x.parent[k]
	}
	return k
}

func (x *identities) union(a, b string) string {
	ra, rb := x.find(a), x.find(b)
	if ra == rb {
		return ra
	}
	// Prefer the login key as the root.
	if strings.HasPrefix(rb, "gh:") && !strings.HasPrefix(ra, "gh:") {
		ra, rb = rb, ra
	}
	x.parent[rb] = ra
	return ra
}

// add registers an author and returns its key.
func (x *identities) add(name, email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	nn := normName(name)
	login, id := NoreplyLogin(email)
	var key string
	if login != "" {
		key = "gh:" + strings.ToLower(login)
		if _, ok := x.parent[key]; !ok {
			x.parent[key] = key
		}
		x.logins[key] = login
		if id > 0 {
			x.ids[key] = id
		}
	}
	if k, ok := x.byEmail[email]; ok && email != "" {
		if key == "" {
			key = k
		} else {
			key = x.union(key, k)
		}
	}
	if k, ok := x.byName[nn]; ok && nn != "" {
		if key == "" {
			key = k
		} else {
			key = x.union(key, k)
		}
	}
	if key == "" {
		key = "n:" + nn
		if nn == "" {
			key = "n:?" + email
		}
		x.parent[key] = key
	}
	key = x.find(key)
	if email != "" {
		x.byEmail[email] = key
	}
	if nn != "" {
		x.byName[nn] = key
	}
	if x.names[key] == nil {
		x.names[key] = map[string]int{}
	}
	if n := strings.TrimSpace(name); n != "" && !strings.Contains(n, "@") {
		x.names[key][n]++
	}
	if IsBot(name) || (login != "" && IsBot(login)) {
		x.bots[key] = true
	}
	return key
}

// root returns the final key of a key after all unions.
func (x *identities) root(k string) string { return x.find(k) }

// displayName is the most used name of a key (never an email).
func (x *identities) displayName(root string) string {
	best, n := "", -1
	for k := range x.parent {
		if x.find(k) != root {
			continue
		}
		for name, c := range x.names[k] {
			if c > n || (c == n && name < best) {
				best, n = name, c
			}
		}
	}
	if best == "" {
		if l := x.login(root); l != "" {
			return l
		}
		return "Sin nombre"
	}
	return best
}

func (x *identities) login(root string) string {
	for k, l := range x.logins {
		if x.find(k) == root {
			return l
		}
	}
	return ""
}

func (x *identities) numericID(root string) int64 {
	for k, id := range x.ids {
		if x.find(k) == root {
			return id
		}
	}
	return 0
}

func (x *identities) isBot(root string) bool {
	for k := range x.bots {
		if x.find(k) == root {
			return true
		}
	}
	return false
}

// PersonID is the public id of a person: a short hash of its key (the key
// holds a login or a name, never an email).
func PersonID(key string) string {
	h := sha256.Sum256([]byte(key))
	return "p" + hex.EncodeToString(h[:])[:10]
}

// Initials of a name (used only by tests and the report).
func Initials(name string) string {
	var out []rune
	for _, f := range strings.FieldsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || r == '-' || r == '_' || r == '.' }) {
		for _, r := range f {
			out = append(out, unicode.ToUpper(r))
			break
		}
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "?"
	}
	return string(out)
}
