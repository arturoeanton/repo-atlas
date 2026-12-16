package redact

import (
	"io"
	"log/slog"
	"regexp"
)

// sensitiveKey matches log attribute keys whose value is always hidden.
var sensitiveKey = regexp.MustCompile(`(?i)token|authorization|cookie|secret|password|passwd|api[_-]?key|credential|session|ticket|database_url|dsn`)

// ReplaceAttr is a slog.HandlerOptions.ReplaceAttr that hides the value of
// sensitive keys (token, authorization, cookie, secret, password…) and masks
// secret-shaped text (gh[pousr]_…, github_pat_…, AKIA…, key=value) in every
// other string, error or Stringer, including the message.
func ReplaceAttr(_ []string, a slog.Attr) slog.Attr {
	if a.Key != slog.MessageKey && a.Key != slog.TimeKey && a.Key != slog.LevelKey && a.Key != slog.SourceKey && sensitiveKey.MatchString(a.Key) {
		return slog.String(a.Key, Mask)
	}
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindString:
		if t := Block(v.String()); t != v.String() {
			return slog.String(a.Key, t)
		}
	case slog.KindAny:
		switch x := v.Any().(type) {
		case error:
			return slog.String(a.Key, Block(x.Error()))
		case interface{ String() string }:
			return slog.String(a.Key, Block(x.String()))
		case []byte:
			return slog.String(a.Key, Block(string(x)))
		}
	}
	return a
}

// NewTextLogger is the process logger of cmd/api and cmd/worker: text to w,
// with ReplaceAttr redaction.
func NewTextLogger(w io.Writer, level slog.Leveler) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: ReplaceAttr}))
}
