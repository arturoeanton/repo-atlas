package inspect

import (
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	redactlib "github.com/arturoeanton/repo-atlas/internal/redact"
)

// secretShapes are the credential formats with a recognizable shape; the
// list lives in internal/redact so whatever is reported is also masked.
var (
	secretShapes = redactlib.Shapes
	redactText   = redactlib.Text
	redactBlock  = redactlib.Block
)

// Assignments of a literal to a secret-looking name. Code requires quotes;
// config files also accept KEY=value.
var (
	secretNameRe  = redactlib.NamePattern
	codeSecretRe  = regexp.MustCompile(`(?i)["']?\b(` + secretNameRe + `)["']?\s*(?::=|=|:)\s*["']([^"'\n]{4,})["']`)
	confSecretRe  = regexp.MustCompile(`(?i)^\s*["']?(` + secretNameRe + `)["']?\s*[:=]\s*["']?([^"'\s#,]{4,})`)
	notSecretName = regexp.MustCompile(`(?i)(?:_|\.|-|^)(?:url|uri|endpoint|header|name|type|path|file|field|param|length|len|expires?|expiry|ttl|env|var|prefix|policy|ref|key_?id|id|enabled|required|format|style|label|placeholder|hint|count|limit|max|min|timeout|secretref|secret_?name|issuer|audience|algorithm|alg|scheme|location|store|provider|mode|kind|strategy|hasher|algo|rule|policy|regex|pattern|field|column|label)$|^(?:token_?type|grant_?type|password_?reset\w*|forgot_?password\w*)$`)
	placeholderRe = regexp.MustCompile(`(?i)^(?:changeme|change_?me|change-me|xxx+|\*+|<[^>]*>|\$\{.*\}|\{\{.*\}\}|%.*%|your[_-].*|example\w*|placeholder|dummy|test\w*|sample\w*|fake\w*|password|secret|token|null|none|nil|undefined|true|false|redacted|todo|tbd|\.\.\.|-+|_+|\$\w+|process\.env.*|os\.getenv.*|env\(.*\)|[a-z]+(?:\.[a-z]+)+)$`)
	envNameRe     = regexp.MustCompile(`^[A-Z][A-Z0-9_]+$`)
	// fillerWordRe: values that describe themselves (demo-secret-token,
	// my-password, Okta-Conf-Password-99!) are fixtures, not credentials.
	fillerWordRe     = regexp.MustCompile(`(?i)demo|dummy|fake|sample|example|placeholder|changeme|passw|secret|token|local|dev[-_]`)
	camelNotSecretRe = regexp.MustCompile(`[a-z0-9](?:Mode|Kind|Type|Name|Field|Policy|Strategy|Rule|Pattern|Env|Header|URL|Url|Path|File|Key[Ii]d|ID|Id|Prefix|Length|Len|TTL|Ttl|Expiry|Endpoint|Context|Purpose|Domain|Scope|Namespace|Label|Version|Topic|Queue|Event|Route|Message|Msg|Description)$`)
	slugRe           = regexp.MustCompile(`^[a-z][a-z0-9]*(?:[-_.][a-z0-9]+)+$|^[a-z]+$`)
	credShapeRe      = regexp.MustCompile(`^[A-Za-z0-9+/=_\-.]{16,}$`)
)

var configTemplateRe = regexp.MustCompile(`(?i)(?:^|[./_-])(?:example|sample|template|dist|tpl|defaults?)(?:[./_-]|$)`)

// isConfigTemplate: .env.example, .env.sample, config.template.yml,
// settings.dist.json…
func isConfigTemplate(p string) bool {
	base := p[strings.LastIndex(p, "/")+1:]
	return configTemplateRe.MatchString(base)
}

// redact hides secret values in a snippet (shared helper, internal/redact).
func redact(s string) string { return redactText(s) }

// RedactText hides secret values in a block of text (used for AI prompts).
func RedactText(s string) string { return redactBlock(s) }

// isShapePlaceholder skips documentation keys: AWS publishes
// AKIAIOSFODNN7EXAMPLE, and xxxx/0000 fill-ins are common in docs.
func isShapePlaceholder(v string) bool {
	u := strings.ToUpper(v)
	return strings.Contains(u, "EXAMPLE") || strings.Contains(u, "XXXXXXXX") || strings.Contains(u, "00000000") || strings.Contains(u, "PLACEHOLDER")
}

func isPlaceholder(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" || placeholderRe.MatchString(v) || envNameRe.MatchString(v) {
		return true
	}
	if strings.ContainsAny(v, " ") || strings.Contains(v, "${") || strings.Contains(v, "{{") || strings.HasPrefix(v, "$") {
		return true
	}
	if strings.Contains(strings.ToUpper(v), "EXAMPLE") { // AWS docs keys (AKIA…EXAMPLE) and similar
		return true
	}
	// a repeated single character (xxxxxxxx, 00000000)
	if strings.Count(v, v[:1]) == len(v) {
		return true
	}
	return false
}

// secretHints are literal fragments of every shape and secret name: a line
// without any of them cannot match (prefilter for the per-line regexes).
var secretHints = []string{"akia", "asia", "-----begin", "gh", "xox", "_live_", "aiza", "eyj", "pass", "pwd", "secret", "token", "api", "key", "credential"}

func mayHoldSecret(lower string) bool {
	for _, h := range secretHints {
		if strings.Contains(lower, h) {
			return true
		}
	}
	return false
}

// secrets scans one file for hardcoded credentials.
func (c *repoCtx) secrets(f *file, surface *[]SecretRef) {
	for i, l := range f.Lines {
		ln := i + 1
		found := false
		ll := strings.ToLower(l)
		if !mayHoldSecret(ll) {
			continue
		}
		for _, sh := range secretShapes {
			for _, m := range sh.Re.FindAllString(l, -1) {
				if isShapePlaceholder(m) {
					continue
				}
				if sh.Kind == "jwt" && f.Lang != langConf {
					// a JWT literal in code is usually a test fixture; still worth flagging (medium)
					c.add("hardcoded-secret", f, ln, opt{sev: me, conf: cm, title: "Token JWT escrito como literal"})
				} else {
					c.add("hardcoded-secret", f, ln, opt{title: "Secreto escrito en el repositorio (" + sh.Kind + ")"})
				}
				*surface = append(*surface, SecretRef{Repo: c.name, Kind: sh.Kind, Evidence: model.Evidence{Repo: c.name, Path: f.Path, Line: ln}})
				found = true
				break
			}
			if found {
				break
			}
		}
		if found {
			continue
		}
		// A template of the configuration (.env.example, config.sample.yml)
		// documents the keys; only a value with a credential's shape (caught
		// above) is a leak there.
		if isConfigTemplate(f.Path) {
			continue
		}
		re := codeSecretRe
		if f.Lang == langConf {
			re = confSecretRe
			if strings.HasSuffix(strings.ToLower(f.Path), ".json") {
				re = codeSecretRe
			}
		}
		m := re.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		name, val := m[1], m[2]
		if notSecretName.MatchString(name) || camelNotSecretRe.MatchString(strings.Trim(name, `"'`)) || isPlaceholder(val) || len(val) < 6 || fillerWordRe.MatchString(val) {
			continue
		}
		// Identifiers (hardcoded-secret, argon2id, keyword) are not secrets;
		// a bare "token" key (lexers, themes) needs a credential-shaped value.
		if slugRe.MatchString(val) && !strings.ContainsAny(val, "0123456789") || slugRe.MatchString(val) && strings.ContainsAny(val, "-_.") {
			continue
		}
		if ln := strings.ToLower(strings.Trim(name, `"'`)); (ln == "token" || ln == "tokens") && !credShapeRe.MatchString(val) {
			continue
		}
		if f.Lang == langConf && (strings.Contains(val, "/") && !strings.Contains(val, "://") || strings.HasPrefix(strings.ToLower(val), "http")) {
			continue // a path or URL, not a credential
		}
		c.add("hardcoded-password", f, ln, opt{title: "Valor literal asignado a «" + name + "»"})
		*surface = append(*surface, SecretRef{Repo: c.name, Kind: "password", Evidence: model.Evidence{Repo: c.name, Path: f.Path, Line: ln}})
	}
}
