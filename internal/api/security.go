package api

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
)

// securityHeaders sets defensive headers on every response. They are set
// before the handler runs, so a handler that serves HTML (a report) can
// replace the CSP with one that allows its inline styles.
func securityHeaders(c fiber.Ctx) error {
	h := &c.Response().Header
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	// The API never serves the SPA: nothing it returns should run scripts or
	// load resources (this also neutralizes scripts inside exported SVG).
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	h.Set("Cache-Control", "no-store")
	return c.Next()
}

// cookieSecure: cookies get the Secure flag when the app is served over https.
func (s *Server) cookieSecure() bool {
	return strings.HasPrefix(s.Cfg.WebURL, "https://") || strings.HasPrefix(s.Cfg.APIURL, "https://")
}

// rateRule is a token bucket: Burst requests at once, one more every Every.
type rateRule struct {
	Burst float64
	Every time.Duration
}

// Per-user limits for the expensive endpoints (in memory, per API process;
// see docs/HARDENING.md, session 1).
var rateRules = map[string]rateRule{
	"analysis": {Burst: 5, Every: 2 * time.Minute},   // clone + analysis
	"ai":       {Burst: 10, Every: 30 * time.Second}, // agent, fix, theory, data model, troubleshoot
	"sync":     {Burst: 3, Every: time.Minute},       // GitHub API listing
	"login":    {Burst: 20, Every: 10 * time.Second}, // per IP: token validation against GitHub
	"report":   {Burst: 5, Every: time.Minute},       // heavy exports (PDF/HTML reports)
	"aiconfig": {Burst: 20, Every: 15 * time.Second}, // AI settings: save, list models (runs agy / calls LM Studio)
}

type bucket struct {
	tokens float64
	last   time.Time
}

// limiter holds the token buckets and the open SSE streams per user.
type limiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	streams map[int64]int
	now     func() time.Time
}

func newLimiter() *limiter {
	return &limiter{buckets: map[string]*bucket{}, streams: map[int64]int{}, now: time.Now}
}

// allow takes a token; when empty it returns the wait until the next one.
func (l *limiter) allow(rule, key string) (bool, time.Duration) {
	r, ok := rateRules[rule]
	if !ok {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.buckets) > 50_000 {
		l.prune(now)
	}
	k := rule + "|" + key
	b := l.buckets[k]
	if b == nil {
		b = &bucket{tokens: r.Burst, last: now}
		l.buckets[k] = b
	}
	b.tokens = math.Min(r.Burst, b.tokens+float64(now.Sub(b.last))/float64(r.Every))
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) * float64(r.Every))
}

// prune drops buckets that are full again (idle long enough).
func (l *limiter) prune(now time.Time) {
	for k, b := range l.buckets {
		if r, ok := rateRules[k[:strings.IndexByte(k, '|')]]; !ok || now.Sub(b.last) > time.Duration(r.Burst)*r.Every {
			delete(l.buckets, k)
		}
	}
}

// maxStreamsPerUser caps concurrent agent SSE streams per user.
const maxStreamsPerUser = 2

func (l *limiter) openStream(userID int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.streams[userID] >= maxStreamsPerUser {
		return false
	}
	l.streams[userID]++
	return true
}

func (l *limiter) closeStream(userID int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.streams[userID]--; l.streams[userID] <= 0 {
		delete(l.streams, userID)
	}
}

func (s *Server) lim() *limiter {
	s.limOnce.Do(func() {
		if s.limiter == nil {
			s.limiter = newLimiter()
		}
	})
	return s.limiter
}

// rateLimit limits a route per user (per client IP before login).
func (s *Server) rateLimit(rule string) fiber.Handler {
	return func(c fiber.Ctx) error {
		key := "ip:" + c.IP()
		if id := user(c).ID; id != 0 {
			key = "u:" + strconv.FormatInt(id, 10)
		}
		if ok, wait := s.lim().allow(rule, key); !ok {
			c.Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			return fail(fiber.StatusTooManyRequests, "demasiadas solicitudes: espera unos segundos e intenta de nuevo")
		}
		return c.Next()
	}
}

// Input limits.
const (
	maxSlugLen     = 100
	maxPathLen     = 1024
	maxQuestionLen = 4000 // agent message and troubleshoot symptom (characters)
	maxHistoryMsg  = 8000 // each history message (characters)
	maxFileLines   = 5000 // lines returned by GET /api/files
	maxRepoParam   = 200
	maxListParam   = 50 // comma-separated items in query filters
)

// validSlug accepts what slugify produces (and the demo "acme").
func validSlug(s string) bool {
	if s == "" || len(s) > maxSlugLen {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

// validRepoPath rejects paths that cannot be an analyzed file: absolute,
// with "..", backslashes or control characters, or too long. Files are only
// read from repo_files, so this is defense in depth.
func validRepoPath(p string) bool {
	if p == "" || len(p) > maxPathLen || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\x00") {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." {
			return false
		}
	}
	return true
}

// truncRunes cuts s to at most n characters without splitting UTF-8.
func truncRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
