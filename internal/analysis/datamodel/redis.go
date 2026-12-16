package datamodel

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// KeyPattern is a Redis key pattern built from the string literals of the
// key argument ("session:"+id → session:*).
type KeyPattern struct {
	ID        string           `json:"id"` // redis:<pattern>
	Pattern   string           `json:"pattern"`
	Structure string           `json:"structure"` // string | hash | list | set | zset | stream | "" (unknown)
	TTL       bool             `json:"ttl"`       // an expiration is set somewhere
	Commands  []string         `json:"commands"`
	Readers   []string         `json:"readers"`
	Writers   []string         `json:"writers"`
	Evidence  []model.Evidence `json:"evidence"`
}

// RuleNoTTL flags session/cache/token keys written without an expiration.
const RuleNoTTL = "redis-no-ttl"

type rawKey struct {
	pattern, structure string
	ttl                bool
	cmds               []string
	read, write        bool
	ev                 []model.Evidence
}

type redisCmd struct {
	structure string
	write     bool
	ttl       bool // the command itself sets an expiration
	ttlArg    int  // index (after the key) of an optional expiration argument; -1 none
}

// redisCmds is indexed by the lowercased command / method name.
var redisCmds = map[string]redisCmd{
	"set": {"string", true, false, 1}, "setnx": {"string", true, false, 1}, "setex": {"string", true, true, -1}, "psetex": {"string", true, true, -1},
	"get": {"string", false, false, -1}, "getset": {"string", true, false, -1}, "mget": {"string", false, false, -1}, "getex": {"string", false, true, -1},
	"incr": {"string", true, false, -1}, "incrby": {"string", true, false, -1}, "decr": {"string", true, false, -1}, "decrby": {"string", true, false, -1}, "append": {"string", true, false, -1},
	"hset": {"hash", true, false, -1}, "hmset": {"hash", true, false, -1}, "hsetnx": {"hash", true, false, -1}, "hget": {"hash", false, false, -1}, "hgetall": {"hash", false, false, -1},
	"hmget": {"hash", false, false, -1}, "hdel": {"hash", true, false, -1}, "hincrby": {"hash", true, false, -1}, "hexists": {"hash", false, false, -1}, "hkeys": {"hash", false, false, -1},
	"lpush": {"list", true, false, -1}, "rpush": {"list", true, false, -1}, "lpop": {"list", true, false, -1}, "rpop": {"list", true, false, -1}, "lrange": {"list", false, false, -1},
	"llen": {"list", false, false, -1}, "ltrim": {"list", true, false, -1}, "blpop": {"list", true, false, -1}, "brpop": {"list", true, false, -1}, "lrem": {"list", true, false, -1},
	"sadd": {"set", true, false, -1}, "srem": {"set", true, false, -1}, "smembers": {"set", false, false, -1}, "sismember": {"set", false, false, -1}, "scard": {"set", false, false, -1},
	"zadd": {"zset", true, false, -1}, "zrem": {"zset", true, false, -1}, "zrange": {"zset", false, false, -1}, "zrangebyscore": {"zset", false, false, -1},
	"zrevrange": {"zset", false, false, -1}, "zincrby": {"zset", true, false, -1}, "zscore": {"zset", false, false, -1}, "zcard": {"zset", false, false, -1}, "zremrangebyscore": {"zset", true, false, -1},
	"xadd": {"stream", true, false, -1}, "xrange": {"stream", false, false, -1}, "xlen": {"stream", false, false, -1},
	"expire": {"", true, true, -1}, "pexpire": {"", true, true, -1}, "expireat": {"", true, true, -1}, "del": {"", true, false, -1}, "unlink": {"", true, false, -1},
	"exists": {"", false, false, -1}, "ttl": {"", false, false, -1}, "persist": {"", true, false, -1},
	// StackExchange.Redis
	"stringset": {"string", true, false, 1}, "stringget": {"string", false, false, -1}, "stringincrement": {"string", true, false, -1},
	"hashset": {"hash", true, false, -1}, "hashget": {"hash", false, false, -1}, "hashgetall": {"hash", false, false, -1}, "hashdelete": {"hash", true, false, -1},
	"listleftpush": {"list", true, false, -1}, "listrightpush": {"list", true, false, -1}, "listrange": {"list", false, false, -1},
	"setadd": {"set", true, false, -1}, "setmembers": {"set", false, false, -1}, "sortedsetadd": {"zset", true, false, -1}, "sortedsetrangebyrank": {"zset", false, false, -1},
	"keyexpire": {"", true, true, -1}, "keydelete": {"", true, false, -1}, "keyexists": {"", false, false, -1},
	// Spring RedisTemplate opsForValue().set(...)
}

var (
	redisCallRe = regexp.MustCompile(`\.(\w+)\s*\(`)
	redisDoRe   = regexp.MustCompile(`\.(?:Do|do|send_command|execute_command|call)\s*\(\s*(?:\w+\s*,\s*)?["'](\w+)["']\s*,`)
	fmtVerbAny  = regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z]`)
	interpRe    = regexp.MustCompile(`\$\{[^}]*\}|\{[^}]*\}`)
	ttlKwRe     = regexp.MustCompile(`(?i)\b(?:ex|px|exat|pxat)\s*[=:]|['"](?:EX|PX)['"]|\bexpiry\b|TimeSpan\.|time\.(?:Second|Minute|Hour|Duration)|\bttl\b`)
)

// keyPattern turns a key expression into a pattern: literal parts kept,
// everything computed replaced by *. "" when no literal is involved.
func keyPattern(expr string, consts map[string]string) string {
	e := strings.TrimSpace(expr)
	if v, ok := consts[e]; ok {
		return v
	}
	if m := fmtCallRe.FindString(e); m != "" {
		parts, _ := splitTop(strings.TrimSuffix(e[len(m):], ")"), ',')
		if v, ok := strValue(strings.TrimSpace(parts[0])); ok {
			return fmtVerbAny.ReplaceAllString(v, "*")
		}
		return ""
	}
	if v, ok := strValue(e); ok {
		// f"user:{id}", $"user:{id}", `user:${id}`
		return interpRe.ReplaceAllString(v, "*")
	}
	// Python f-strings and C# interpolations carry a prefix strValue keeps out.
	if len(e) > 2 && (e[0] == 'f' || e[0] == '$') {
		if v, ok := strValue(e[1:]); ok {
			return interpRe.ReplaceAllString(v, "*")
		}
	}
	parts, _ := splitTop(e, '+')
	if len(parts) < 2 {
		return ""
	}
	var b strings.Builder
	lit := false
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if v, ok := strValue(p); ok {
			b.WriteString(v)
			lit = true
		} else if v, ok := consts[p]; ok {
			b.WriteString(v)
			lit = true
		} else if !strings.HasSuffix(b.String(), "*") {
			b.WriteString("*")
		}
	}
	if !lit {
		return ""
	}
	return b.String()
}

func (x *extractor) addKey(pattern string, c redisCmd, name string, ttl bool, ev model.Evidence) {
	if pattern == "" || pattern == "*" {
		return
	}
	if x.keys == nil {
		x.keys = map[string]*rawKey{}
	}
	k, ok := x.keys[pattern]
	if !ok {
		k = &rawKey{pattern: pattern}
		x.keys[pattern] = k
		x.keyOrder = append(x.keyOrder, pattern)
	}
	if k.structure == "" {
		k.structure = c.structure
	}
	k.ttl = k.ttl || ttl
	k.cmds = addUniq(k.cmds, strings.ToUpper(name))
	if c.write {
		k.write = true
	} else {
		k.read = true
	}
	if len(k.ev) < 5 {
		k.ev = append(k.ev, ev)
	}
}

func (x *extractor) parseRedis(s *src, consts map[string]string) {
	text := s.Text
	isGo := strings.ToLower(path.Ext(s.Path)) == ".go"
	for _, m := range redisCallRe.FindAllStringSubmatchIndex(text, -1) {
		name := text[m[2]:m[3]]
		c, ok := redisCmds[strings.ToLower(name)]
		if !ok {
			continue
		}
		args, _ := callArgs(text, m[1]-1)
		parts, _ := splitTop(args, ',')
		if isGo {
			// go-redis always takes a context first: skips gin's c.Set("k", v), header.Set…
			if len(parts) < 2 || !strings.Contains(strings.ToLower(parts[0]), "ctx") && !strings.Contains(parts[0], "context.") {
				continue
			}
			parts = parts[1:]
		}
		if len(parts) == 0 {
			continue
		}
		pat := keyPattern(parts[0], consts)
		ttl := c.ttl
		if c.ttlArg >= 0 && len(parts) > c.ttlArg+1 {
			rest := strings.Join(parts[c.ttlArg+1:], ",")
			if isGo {
				ttl = strings.TrimSpace(parts[c.ttlArg+1]) != "0"
			} else {
				ttl = ttlKwRe.MatchString(rest) || len(parts) > c.ttlArg+2 && strings.TrimSpace(parts[c.ttlArg+1]) != ""
			}
		}
		x.addKey(pat, c, name, ttl, x.ev(s, m[2]))
	}
	for _, m := range redisDoRe.FindAllStringSubmatchIndex(text, -1) {
		name := text[m[2]:m[3]]
		c, ok := redisCmds[strings.ToLower(name)]
		if !ok {
			continue
		}
		args, _ := callArgs(text, strings.IndexByte(text[m[0]:], '(')+m[0])
		parts, _ := splitTop(args, ',')
		for i, p := range parts {
			if v, ok := strValue(strings.TrimSpace(p)); ok && strings.EqualFold(v, name) && i+1 < len(parts) {
				ttl := c.ttl || c.ttlArg >= 0 && ttlKwRe.MatchString(strings.Join(parts[i+1:], ","))
				x.addKey(keyPattern(parts[i+1], consts), c, name, ttl, x.ev(s, m[0]))
				break
			}
		}
	}
}

var volatileKeyRe = regexp.MustCompile(`(?i)session|cache|token|otp|nonce|lock|ratelimit|rate_limit|throttle|tmp|temp|verify|reset`)

// buildKeys merges the key patterns of every repo.
func buildKeys(datas []RepoData) ([]KeyPattern, []Sensitive) {
	byPat := map[string]*KeyPattern{}
	var order []string
	for _, rd := range datas {
		for _, k := range rd.Keys {
			kp, ok := byPat[k.pattern]
			if !ok {
				kp = &KeyPattern{ID: "redis:" + k.pattern, Pattern: k.pattern}
				byPat[k.pattern] = kp
				order = append(order, k.pattern)
			}
			if kp.Structure == "" {
				kp.Structure = k.structure
			}
			kp.TTL = kp.TTL || k.ttl
			for _, c := range k.cmds {
				kp.Commands = addUniq(kp.Commands, c)
			}
			if k.read {
				kp.Readers = addUniq(kp.Readers, rd.Repo)
			}
			if k.write {
				kp.Writers = addUniq(kp.Writers, rd.Repo)
			}
			kp.Evidence = dedupeEv(append(kp.Evidence, k.ev...), 6)
		}
	}
	sort.Strings(order)
	out := []KeyPattern{}
	var sens []Sensitive
	for _, p := range order {
		kp := byPat[p]
		sort.Strings(kp.Readers)
		sort.Strings(kp.Writers)
		kp.normalize()
		out = append(out, *kp)
		if !kp.TTL && len(kp.Writers) > 0 && volatileKeyRe.MatchString(kp.Pattern) && len(kp.Evidence) > 0 {
			sens = append(sens, Sensitive{ID: RuleNoTTL + ":" + kp.ID, Rule: RuleNoTTL, Severity: model.SevLow,
				Title: "Las claves " + kp.Pattern + " se escriben sin expiración (TTL): crecen sin límite y retienen datos de sesión o caché", Evidence: kp.Evidence[0]})
		}
	}
	return out, sens
}

func (k *KeyPattern) normalize() {
	for _, p := range []*[]string{&k.Commands, &k.Readers, &k.Writers} {
		if *p == nil {
			*p = []string{}
		}
	}
	if k.Evidence == nil {
		k.Evidence = []model.Evidence{}
	}
}
