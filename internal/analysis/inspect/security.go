package inspect

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Security inspects every repo for vulnerabilities and builds the attack
// surface. The data model provides the SQL built by concatenation (the
// sql-concat detector of «Datos», shared here as sql-injection).
func Security(repos []model.RepoResult, sources map[string]map[string][]byte, dm datamodel.DataModel) Inspection {
	out := Inspection{Kind: KindSecurity, Categories: categoriesFor(KindSecurity)}
	for i := range repos {
		r := &repos[i]
		c := newRepoCtx(KindSecurity, r, sources[r.Repo.Name])
		if c.hasCode() {
			out.AnalyzedRepos = append(out.AnalyzedRepos, c.name)
		}
		var secrets []SecretRef
		c.sqlInjection(dm)
		for _, f := range c.files {
			c.secrets(f, &secrets)
			if f.Lang == langConf {
				c.confTransport(f)
				continue
			}
			c.injection(f)
			c.ssrfAndPath(f)
			c.xss(f)
			c.crypto(f)
			c.transport(f)
			c.jwt(f)
			c.configExposure(f)
			c.deserialization(f)
		}
		pub, unauth := c.authSurface()
		c.raiseUnauthenticated(unauth)
		out.AttackSurface.PublicEntries = append(out.AttackSurface.PublicEntries, pub...)
		out.AttackSurface.Unauthenticated = append(out.AttackSurface.Unauthenticated, unauth...)
		out.AttackSurface.Secrets = append(out.AttackSurface.Secrets, secrets...)
		out.Findings = append(out.Findings, c.finish()...)
	}
	sortFindings(out.Findings)
	out.Summary = summarize(KindSecurity, out.Findings, len(out.AnalyzedRepos) > 0)
	out.Normalize(KindSecurity)
	return out
}

// raiseUnauthenticated: a sink reached from a route without authentication
// is exploitable by anyone on the network, so a medium finding becomes high.
func (c *repoCtx) raiseUnauthenticated(unauth []SurfaceItem) {
	open := map[string]bool{}
	for _, u := range unauth {
		open[u.Trigger] = true
	}
	for i := range c.out {
		x := &c.out[i]
		if x.Entry == "" || !open[x.Entry] || x.Severity != me || x.Confidence == cb {
			continue
		}
		switch x.Category {
		case "injection", "ssrf", "path", "deserialization", "xss":
			x.Severity = hi
			x.Description += " La entrada " + x.Entry + " no exige autenticación: cualquiera puede llegar hasta aquí."
		}
	}
}

// ---- injection ----

func (c *repoCtx) sqlInjection(dm datamodel.DataModel) {
	for _, s := range dm.Sensitive {
		if s.Rule != datamodel.RuleConcat || s.Evidence.Repo != c.name {
			continue
		}
		f := c.byPath[s.Evidence.Path]
		if f == nil {
			continue
		}
		o := opt{title: "Consulta SQL armada con valores no constantes", detail: "Detalle de «Datos»: " + s.Title + "."}
		if fn, ok := c.funcAt(f.Path, s.Evidence.Line); ok {
			if rc, ok := c.entryFor(fn.ID); ok {
				o.conf = ca
				if !rc.Direct {
					o.conf = cm
				}
				o.title = "Inyección SQL alcanzable desde " + trigger(rc.Entry)
			} else {
				o.conf = cm
			}
		}
		c.add("sql-injection", f, s.Evidence.Line, o)
	}
}

var (
	goExecRe     = regexp.MustCompile(`\bexec\.Command(?:Context)?\(`)
	javaExecRe   = regexp.MustCompile(`\.exec\(|\bnew\s+ProcessBuilder\(`)
	pySubRe      = regexp.MustCompile(`\bsubprocess\.(?:run|call|Popen|check_output|check_call)\(`)
	pyOsRe       = regexp.MustCompile(`\bos\.(?:system|popen)\(`)
	jsExecRe     = regexp.MustCompile(`(?:^|[^.\w]|\b(?:child_process|cp|childProcess|proc)\.)(?:exec|execSync)\(`)
	csProcRe     = regexp.MustCompile(`\bProcess\.Start\(|\bnew\s+ProcessStartInfo\(`)
	jsEvalRe     = regexp.MustCompile(`(?:^|[^.\w])eval\(|\bnew\s+Function\(`)
	pyEvalRe     = regexp.MustCompile(`(?:^|[^.\w])(?:eval|exec)\(`)
	shellNames   = map[string]bool{`"sh"`: true, `"bash"`: true, `"/bin/sh"`: true, `"/bin/bash"`: true, `"cmd"`: true, `"cmd.exe"`: true, `"powershell"`: true, `"zsh"`: true}
	shellTrueRe  = regexp.MustCompile(`\bshell\s*=\s*True\b`)
	jsChildImpRe = regexp.MustCompile(`child_process`)
)

func (c *repoCtx) argTaint(f *file, line int, arg string) (bool, model.Function, bool) {
	fn, ok := c.funcAt(f.Path, line)
	return c.tainted(f, fn, ok, arg), fn, ok
}

func (c *repoCtx) injectionHit(rule string, f *file, cl call, arg string, base string) {
	t, _, _ := c.argTaint(f, cl.Line, arg)
	o := opt{conf: cm, title: base}
	if t {
		o.conf = ca
		o.title = base + " con datos de la petición"
	} else if fn, ok := c.funcAt(f.Path, cl.Line); !ok || !c.isHandlerOrReached(fn) {
		// Not fed by the request nor reachable from a public entry (CLI,
		// internal job): worth a look, not an emergency.
		o.sev = me
	}
	c.add(rule, f, cl.Line, o)
}

func (c *repoCtx) injection(f *file) {
	switch f.Lang {
	case langGo:
		for _, cl := range f.calls(goExecRe) {
			args := cl.Args
			if strings.HasPrefix(cl.Text, "exec.CommandContext") && len(args) > 0 {
				args = args[1:]
			}
			if len(args) == 0 {
				continue
			}
			if shellNames[args[0]] && len(args) >= 3 && args[1] == `"-c"` && !isConst(args[2]) {
				c.injectionHit("command-injection", f, cl, args[2], "Comando de shell (sh -c) armado con valores no constantes")
			} else if !isConst(args[0]) {
				// A binary resolved by the program (LookPath, config) is not
				// an injection; only an executable taken from the request is.
				if t, _, _ := c.argTaint(f, cl.Line, args[0]); t {
					c.injectionHit("command-injection", f, cl, args[0], "Ejecutable elegido por la petición")
				}
			}
		}
	case langJava:
		for _, cl := range f.calls(javaExecRe) {
			if len(cl.Args) == 0 || !strings.Contains(cl.Text, "ProcessBuilder") && !strings.Contains(f.Code[max(0, cl.Off-40):cl.Off+1], "Runtime") {
				continue
			}
			for _, a := range cl.Args {
				if !isConst(a) && (strings.Contains(a, "+") || strings.Contains(a, "format(") || strings.Contains(cl.Text, "exec(")) {
					c.injectionHit("command-injection", f, cl, a, "Comando del sistema armado con valores no constantes")
					break
				}
			}
		}
	case langPy:
		for _, cl := range f.calls(pySubRe) {
			if len(cl.Args) > 0 && shellTrueRe.MatchString(cl.Text) && !isConst(cl.Args[0]) {
				c.injectionHit("command-injection", f, cl, cl.Args[0], "subprocess con shell=True y un comando no constante")
			}
		}
		for _, cl := range f.calls(pyOsRe) {
			if len(cl.Args) > 0 && !isConst(cl.Args[0]) {
				c.injectionHit("command-injection", f, cl, cl.Args[0], "os.system/os.popen con un comando no constante")
			}
		}
		for _, cl := range f.calls(pyEvalRe) {
			if len(cl.Args) > 0 && !isConst(cl.Args[0]) {
				c.injectionHit("code-eval", f, cl, cl.Args[0], "eval/exec de un texto no constante")
			}
		}
	case langJS:
		if jsChildImpRe.MatchString(f.Code) {
			for _, cl := range f.calls(jsExecRe) {
				if len(cl.Args) > 0 && !isConst(cl.Args[0]) {
					c.injectionHit("command-injection", f, cl, cl.Args[0], "child_process.exec con un comando no constante")
				}
			}
		}
		for _, cl := range f.calls(jsEvalRe) {
			for _, a := range cl.Args {
				if !isConst(a) {
					c.injectionHit("code-eval", f, cl, a, "eval/new Function de un texto no constante")
					break
				}
			}
		}
	case langCS:
		for _, cl := range f.calls(csProcRe) {
			for _, a := range cl.Args {
				if !isConst(a) && (strings.Contains(a, "+") || strings.Contains(a, "$\"") || strings.Contains(a, "Format(")) {
					c.injectionHit("command-injection", f, cl, a, "Process.Start con argumentos armados por concatenación")
					break
				}
			}
		}
	}
}

// ---- SSRF and path traversal ----

var (
	httpSinks = map[string]*regexp.Regexp{
		langGo: regexp.MustCompile(`\bhttp\.(?:Get|Post|Head|PostForm|NewRequest|NewRequestWithContext)\(`),
		langJS: regexp.MustCompile(`(?:^|[^.\w])fetch\(|\baxios(?:\.(?:get|post|put|patch|delete|head|request))?\(|\bgot(?:\.(?:get|post|put|patch|delete))?\(|\bhttps?\.(?:get|request)\(`),
		// session/client only bare or on self: db.session.delete(x) is SQLAlchemy, not HTTP.
		langPy:   regexp.MustCompile(`\b(?:requests|httpx)\.(?:get|post|put|patch|delete|head|request)\(|(?:^|[^.\w]|\bself\.)(?:session|client|http)\.(?:get|post|put|patch|delete|head|request)\(|\burlopen\(`),
		langJava: regexp.MustCompile(`\bnew\s+URL\(|\brestTemplate\.(?:getForObject|getForEntity|postForObject|postForEntity|exchange)\(|\.uri\(|URI\.create\(`),
		langCS:   regexp.MustCompile(`\.(?:GetAsync|PostAsync|PutAsync|DeleteAsync|GetStringAsync|GetFromJsonAsync|PostAsJsonAsync|GetStreamAsync)\(|\bnew\s+Uri\(`),
	}
	fileSinks = map[string]*regexp.Regexp{
		langGo:   regexp.MustCompile(`\bos\.(?:Open|ReadFile|OpenFile|Create|WriteFile|Remove|RemoveAll)\(|\bhttp\.ServeFile\(|\bioutil\.ReadFile\(`),
		langJS:   regexp.MustCompile(`\bfs(?:\.promises)?\.(?:readFile|readFileSync|createReadStream|writeFile|writeFileSync|unlink|unlinkSync|createWriteStream)\(|\bres\.(?:sendFile|download)\(`),
		langPy:   regexp.MustCompile(`(?:^|[^.\w])open\(|\bsend_file\(|\bFileResponse\(|\bos\.remove\(`),
		langJava: regexp.MustCompile(`\bnew\s+File(?:InputStream|OutputStream|Reader|Writer)?\(|\bPaths\.get\(|\bFiles\.(?:readAllBytes|readString|newInputStream|readAllLines|delete|write)\(`),
		langCS:   regexp.MustCompile(`\bFile\.(?:ReadAllText|ReadAllBytes|OpenRead|WriteAllText|WriteAllBytes|Delete|Open)\(|\bPhysicalFile\(`),
	}
	pathGuardRe = regexp.MustCompile(`filepath\.(?:Clean|Rel|Base|IsLocal)|securejoin|SecureJoin|secure_filename|os\.path\.(?:realpath|abspath|basename|normpath)|GetFullPath|GetFileName|\.normalize\(\)|path\.basename|path\.normalize|startsWith|HasPrefix|startswith|StartsWith|toRealPath|getCanonicalPath`)
	encodeRe    = regexp.MustCompile(`PathEscape|QueryEscape|encodeURIComponent|quote\(|urlencode|UrlEncode|EscapeDataString|URLEncoder`)
)

func (c *repoCtx) ssrfAndPath(f *file) {
	if re := httpSinks[f.Lang]; re != nil {
		for _, cl := range f.calls(re) {
			idx := 0
			switch {
			case strings.HasPrefix(cl.Text, "http.NewRequestWithContext"):
				idx = 2
			case strings.HasPrefix(cl.Text, "http.NewRequest"):
				idx = 1
			case strings.Contains(cl.Text, ".request(") && f.Lang == langPy:
				idx = 1
			}
			if idx >= len(cl.Args) {
				continue
			}
			arg := cl.Args[idx]
			if isConst(arg) {
				continue
			}
			t, _, _ := c.argTaint(f, cl.Line, arg)
			if !t {
				continue
			}
			if encodeRe.MatchString(arg) {
				continue
			}
			// A single variable: analyze the expression it was built from.
			if fn, ok := c.funcAt(f.Path, cl.Line); ok && identOnlyRe.MatchString(arg) {
				if rhs := lastAssign(f, fn.Start, cl.Line, arg); rhs != "" {
					arg = rhs
				}
			}
			parts := splitTopOp(arg, '+')
			first := strings.TrimSpace(parts[0])
			fn, ok := c.funcAt(f.Path, cl.Line)
			headTainted := c.tainted(f, fn, ok, first) && len(parts) == 1 || strings.HasPrefix(first, "`${") || strings.HasPrefix(first, "f\"{") || strings.HasPrefix(first, "f'{")
			if headTainted {
				c.add("ssrf", f, cl.Line, opt{sev: hi, conf: cm, title: "URL de destino controlada por la entrada del usuario"})
			} else {
				c.add("ssrf", f, cl.Line, opt{detail: "El host sale de configuración, pero la ruta o los parámetros llevan la entrada sin codificar."})
			}
		}
	}
	if re := fileSinks[f.Lang]; re != nil {
		for _, cl := range f.calls(re) {
			if len(cl.Args) == 0 {
				continue
			}
			hit := ""
			for _, a := range cl.Args {
				if isConst(a) {
					continue
				}
				if t, _, _ := c.argTaint(f, cl.Line, a); t {
					hit = a
					break
				}
			}
			if hit == "" {
				continue
			}
			fn, ok := c.funcAt(f.Path, cl.Line)
			body := f.span(cl.Line-8, cl.Line)
			if ok {
				body = f.span(fn.Start, fn.End)
			}
			if pathGuardRe.MatchString(body) {
				continue
			}
			c.add("path-traversal", f, cl.Line, opt{})
		}
	}
}

// ---- XSS ----

var (
	dangerRe    = regexp.MustCompile(`dangerouslySetInnerHTML\s*=\s*\{\{\s*__html\s*:\s*([^}]*)\}\}`)
	innerRe     = regexp.MustCompile(`\.(?:innerHTML|outerHTML)\s*\+?=\s*([^;\n]+)`)
	adjacentRe  = regexp.MustCompile(`\.insertAdjacentHTML\(`)
	vhtmlRe     = regexp.MustCompile(`\bv-html\s*=\s*"([^"]+)"`)
	docWriteRe  = regexp.MustCompile(`\bdocument\.write(?:ln)?\(`)
	goTplHTMLRe = regexp.MustCompile(`\btemplate\.(?:HTML|JS|URL)\(`)
	htmlRawRe   = regexp.MustCompile(`\bHtml\.Raw\(`)
	sanitizeRe  = regexp.MustCompile(`(?i)sanitiz|DOMPurify|purify|escape|bluemonday|xss\(`)
)

var interpRe2 = regexp.MustCompile(`\$\{([^{}]*(?:\{[^{}]*\}[^{}]*)*)\}`)

// allInterpEscaped: every ${…} of a template literal goes through an escape
// or sanitize call, or is a number.
func allInterpEscaped(tpl string) bool {
	for _, m := range interpRe2.FindAllStringSubmatch(tpl, -1) {
		x := strings.TrimSpace(m[1])
		if sanitizeRe.MatchString(x) || numRe.MatchString(x) || strings.HasSuffix(x, ".length") {
			continue
		}
		return false
	}
	return true
}

var ternaryConstRe = regexp.MustCompile(`^[\w.!() ]+\?\s*("[^"]*"|'[^']*')\s*:\s*("[^"]*"|'[^']*')$`)

// fromParam tells whether an expression uses a parameter of its function
// (data handed in by the caller: props, arguments) or request data.
func (c *repoCtx) fromParam(f *file, line int, expr string) bool {
	fn, ok := c.funcAt(f.Path, line)
	if !ok {
		return false
	}
	if c.tainted(f, fn, true, expr) {
		return true
	}
	ps := map[string]bool{}
	for _, p := range paramNames(c.signature(fn), f.Lang) {
		ps[strings.Trim(p, "{} ")] = true
	}
	return mentionsAny(expr, ps)
}

func (c *repoCtx) xss(f *file) {
	switch f.Lang {
	case langJS:
		for _, m := range dangerRe.FindAllStringSubmatchIndex(f.Code, -1) {
			v := f.Code[m[2]:m[3]]
			if isConst(v) || sanitizeRe.MatchString(v) {
				continue
			}
			c.add("xss", f, f.line(m[0]), opt{title: "dangerouslySetInnerHTML con un valor no constante"})
		}
		for _, m := range innerRe.FindAllStringSubmatchIndex(f.Code, -1) {
			v := strings.TrimSpace(f.Code[m[2]:m[3]])
			if strings.ContainsAny(v, `"'`) {
				// the value may hold a ';' inside a string ("&laquo;"): take the rest of the line
				end := strings.IndexByte(f.Code[m[2]:], '\n')
				if end < 0 {
					end = len(f.Code) - m[2]
				}
				v = strings.TrimSuffix(strings.TrimSpace(f.Code[m[2]:m[2]+end]), ";")
			}
			if strings.HasPrefix(v, "`") {
				// a (multi-line) template literal: safe when every ${…} is escaped
				if end := strings.IndexByte(f.Code[m[2]+strings.Index(f.Code[m[2]:], "`")+1:], '`'); end >= 0 {
					start := m[2] + strings.Index(f.Code[m[2]:], "`")
					v = f.Code[start : start+end+2]
				}
				if allInterpEscaped(v) {
					continue
				}
			}
			if isConst(v) || sanitizeRe.MatchString(v) || ternaryConstRe.MatchString(v) {
				continue
			}
			o := opt{title: "innerHTML asignado con un valor no constante"}
			if !c.fromParam(f, f.line(m[0]), v) {
				// built locally (escaped pieces joined, generated SVG): the
				// rule cannot follow the data, so it only asks for a look.
				o.conf, o.sev = cb, lo
			}
			c.add("xss", f, f.line(m[0]), o)
		}
		for _, re := range []*regexp.Regexp{adjacentRe, docWriteRe} {
			for _, cl := range f.calls(re) {
				if n := len(cl.Args); n > 0 && !isConst(cl.Args[n-1]) && !sanitizeRe.MatchString(cl.Args[n-1]) {
					c.add("xss", f, cl.Line, opt{title: "HTML escrito en el documento con un valor no constante"})
				}
			}
		}
		for _, m := range vhtmlRe.FindAllStringSubmatchIndex(f.Code, -1) {
			if !sanitizeRe.MatchString(f.Code[m[2]:m[3]]) {
				c.add("xss", f, f.line(m[0]), opt{title: "v-html con datos dinámicos"})
			}
		}
	case langGo:
		for _, cl := range f.calls(goTplHTMLRe) {
			if len(cl.Args) > 0 && !isConst(cl.Args[0]) && !sanitizeRe.MatchString(cl.Args[0]) {
				c.add("xss", f, cl.Line, opt{title: "template.HTML con un valor no constante (desactiva el escape)"})
			}
		}
	case langCS:
		for _, cl := range f.calls(htmlRawRe) {
			if len(cl.Args) > 0 && !isConst(cl.Args[0]) && !sanitizeRe.MatchString(cl.Args[0]) {
				c.add("xss", f, cl.Line, opt{title: "Html.Raw con un valor no constante"})
			}
		}
	}
}

// ---- crypto ----

var (
	weakHashRe = map[string]*regexp.Regexp{
		langGo:   regexp.MustCompile(`\b(?:md5|sha1)\.(?:New|Sum)\(`),
		langJava: regexp.MustCompile(`MessageDigest\.getInstance\(\s*"(?i:MD5|SHA-?1)"|DigestUtils\.(?:md5|sha1)\w*\(`),
		langPy:   regexp.MustCompile(`\bhashlib\.(?:md5|sha1)\(|\bhashlib\.new\(\s*["'](?i:md5|sha1)["']`),
		langJS:   regexp.MustCompile(`createHash\(\s*['"](?i:md5|sha1)['"]`),
		langCS:   regexp.MustCompile(`\b(?:MD5|SHA1)\.(?:Create|HashData)\(|\bnew\s+(?:MD5|SHA1)(?:CryptoServiceProvider|Managed)\(`),
	}
	weakCipherRe = map[string]*regexp.Regexp{
		langGo:   regexp.MustCompile(`\bdes\.(?:NewCipher|NewTripleDESCipher)\(|\brc4\.NewCipher\(`),
		langJava: regexp.MustCompile(`Cipher\.getInstance\(\s*"(?:DES|DESede|RC4|ARCFOUR|Blowfish|AES"|[^"]*/ECB/)`),
		langPy:   regexp.MustCompile(`\b(?:DES|DES3|ARC4|Blowfish)\.new\(|\bMODE_ECB\b|\bmodes\.ECB\(|algorithms\.(?:TripleDES|ARC4|Blowfish)\(`),
		langJS:   regexp.MustCompile(`createCipheriv?\(\s*['"](?i:des[\w-]*|rc4|bf[\w-]*|aes-\d+-ecb)['"]`),
		langCS:   regexp.MustCompile(`\b(?:DES|TripleDES|RC2)\.Create\(|\bnew\s+(?:DES|TripleDES|RC2)CryptoServiceProvider\(|CipherMode\.ECB`),
	}
	randRe = map[string]*regexp.Regexp{
		langGo:   regexp.MustCompile(`\brand\.(?:Intn|Int|Int31|Int63|Int63n|Uint32|Uint64|Read|Float64|N|IntN)\(`),
		langJS:   regexp.MustCompile(`\bMath\.random\(\)`),
		langPy:   regexp.MustCompile(`\brandom\.(?:random|randint|choice|choices|getrandbits|randrange|sample)\(`),
		langJava: regexp.MustCompile(`\bnew\s+Random\(|\bMath\.random\(\)|\bThreadLocalRandom\.current\(\)`),
		langCS:   regexp.MustCompile(`\bnew\s+Random\(`),
	}
	secCtxRe     = regexp.MustCompile(`(?i)token|secret|passw|salt|nonce|otp|session|api_?key|apikey|csrf|reset|verif|\bkey\b|crypt|signature|auth`)
	nonSecHashRe = regexp.MustCompile(`(?i)etag|cache|checksum|dedup|content.?hash|258EAFA5-E914-47DA-95CA-C5AB0DC85B11|websocket|gravatar`)
	passCtxRe    = regexp.MustCompile(`(?i)passw|pwd|token|secret|credential|apikey|api_key`)
	fixedIVRe    = regexp.MustCompile(`(?i)\b\w*(?:iv|salt|nonce)\b\s*(?::=|=|:)\s*(?:\[\]byte\(|bytes\(|b|Encoding\.\w+\.GetBytes\(|new byte\[\]\s*\{)?\s*["'][^"'\n]{4,}["']|new\s+IvParameterSpec\(\s*"`)
	bcryptCost   = regexp.MustCompile(`bcrypt\.GenerateFromPassword\([^,]+,\s*(\d+)\s*\)|bcrypt\.gensalt\(\s*(?:rounds\s*=\s*)?(\d+)|bcrypt\.(?:hash|hashSync|genSalt|genSaltSync)\((?:[^,()]+,\s*)?(\d+)\s*\)|new\s+BCryptPasswordEncoder\(\s*(\d+)|BCrypt\.(?:HashPassword|GenerateSalt)\((?:[^,()]+,\s*)?(\d+)\s*\)`)
	mathRandImp  = regexp.MustCompile(`"math/rand(?:/v2)?"`)
)

func (c *repoCtx) crypto(f *file) {
	if re := weakHashRe[f.Lang]; re != nil {
		for _, m := range re.FindAllStringIndex(f.Code, -1) {
			ln := f.line(m[0])
			ctx := f.span(ln-2, ln+2)
			if fn, ok := c.funcAt(f.Path, ln); ok {
				ctx += " " + fn.Name
			}
			if passCtxRe.MatchString(stripStrings(ctx)) {
				c.add("weak-hash", f, ln, opt{sev: hi, title: "Hash débil (MD5/SHA-1) usado para contraseñas o tokens"})
			} else if nonSecHashRe.MatchString(ctx) {
				continue // ETag, cache key, checksum, WebSocket handshake (RFC 6455)
			} else {
				c.add("weak-hash", f, ln, opt{})
			}
		}
	}
	if re := weakCipherRe[f.Lang]; re != nil {
		for _, m := range re.FindAllStringIndex(f.Code, -1) {
			c.add("weak-cipher", f, f.line(m[0]), opt{})
		}
	}
	if re := randRe[f.Lang]; re != nil && (f.Lang != langGo || mathRandImp.MatchString(f.Code)) {
		for _, m := range re.FindAllStringIndex(f.Code, -1) {
			ln := f.line(m[0])
			ctx := stripStrings(f.codeLine(ln))
			if fn, ok := c.funcAt(f.Path, ln); ok {
				ctx += " " + fn.Name
			}
			if secCtxRe.MatchString(ctx) {
				c.add("insecure-random", f, ln, opt{})
			}
		}
	}
	if !f.mentions("iv", "salt", "nonce") {
		goto bcrypt
	}
	for _, m := range fixedIVRe.FindAllStringIndex(f.Code, -1) {
		c.add("hardcoded-iv", f, f.line(m[0]), opt{})
	}
bcrypt:
	if !f.mentions("bcrypt") {
		return
	}
	for _, m := range bcryptCost.FindAllStringSubmatchIndex(f.Code, -1) {
		for g := 2; g+1 < len(m); g += 2 {
			if m[g] < 0 {
				continue
			}
			if n, err := strconv.Atoi(f.Code[m[g]:m[g+1]]); err == nil && n < 10 {
				c.add("bcrypt-low-cost", f, f.line(m[0]), opt{title: "Costo de bcrypt " + strconv.Itoa(n) + " (< 10)"})
			}
		}
	}
}

// ---- transport ----

var (
	tlsOffRe = map[string]*regexp.Regexp{
		langGo:   regexp.MustCompile(`InsecureSkipVerify\s*:\s*true`),
		langPy:   regexp.MustCompile(`\bverify\s*=\s*False\b|ssl\._create_unverified_context|\bCERT_NONE\b|check_hostname\s*=\s*False`),
		langJS:   regexp.MustCompile(`rejectUnauthorized\s*:\s*false|NODE_TLS_REJECT_UNAUTHORIZED\s*\]?\s*=\s*['"]?0`),
		langJava: regexp.MustCompile(`NoopHostnameVerifier|ALLOW_ALL_HOSTNAME_VERIFIER|setHostnameVerifier\(\s*\(\s*\w+\s*,\s*\w+\s*\)\s*->\s*true|TrustAllStrategy|getAcceptedIssuers\(\)\s*\{\s*return\s+(?:null|new\s+X509Certificate\[0\])`),
		langCS:   regexp.MustCompile(`(?s)(?:ServerCertificateCustomValidationCallback|ServerCertificateValidationCallback|RemoteCertificateValidationCallback)\s*\+?=\s*(?:\([^)]*\)|\w+)\s*=>\s*true\b|DangerousAcceptAnyServerCertificateValidator`),
	}
	devGuardRe     = regexp.MustCompile(`(?i)\bif\b[^\n{]*(?:dev|insecure|skip_?verify|skipverify|debug|local|test)`)
	grpcInsecureRe = regexp.MustCompile(`insecure\.NewCredentials\(\)|grpc\.WithInsecure\(\)|usePlaintext\(\)|ChannelCredentials\.Insecure|grpc\.insecure_channel\(|credentials\.createInsecure\(\)`)
	httpURLRe      = regexp.MustCompile(`\bhttp://([A-Za-z0-9.\-_]+)`)
	localHostRe    = regexp.MustCompile(`^(?:localhost|127\.\d+\.\d+\.\d+|0\.0\.0\.0|\[?::1\]?|host\.docker\.internal)$|\.(?:local|localhost|test|example)$`)
	schemaHostRe   = regexp.MustCompile(`(?i)(?:^|\.)(?:w3\.org|apache\.org|json-schema\.org|schemas?\.\w+|xmlsoap\.org|maven\.apache\.org|example\.(?:com|org)|springframework\.org|microsoft\.com|opensource\.org|purl\.org|xml\.org|ietf\.org)$`)
)

func (c *repoCtx) transport(f *file) {
	if re := tlsOffRe[f.Lang]; re != nil {
		for _, m := range re.FindAllStringIndex(f.Code, -1) {
			ln := f.line(m[0])
			if !re.MatchString(stripStrings(f.codeLine(ln))) && !strings.Contains(f.Code[m[0]:m[1]], "\n") {
				continue // the pattern is inside a string literal (a rule table, a message)
			}
			if devGuardRe.MatchString(f.span(ln-3, ln)) || strings.Contains(f.rawLine(ln), "nolint") {
				continue // behind an explicit dev/insecure flag, or acknowledged
			}
			c.add("tls-verify-disabled", f, ln, opt{noEntry: true})
		}
	}
	if !f.mentions("insecure", "plaintext") {
		return
	}
	for _, m := range grpcInsecureRe.FindAllStringIndex(f.Code, -1) {
		c.add("plaintext-transport", f, f.line(m[0]), opt{noEntry: true, title: "Canal gRPC sin TLS (credenciales inseguras)"})
	}
}

// confTransport flags plaintext URLs to other services and TLS switches in config files.
func (c *repoCtx) confTransport(f *file) {
	for i, l := range f.Lines {
		if strings.Contains(l, "NODE_TLS_REJECT_UNAUTHORIZED") && regexp.MustCompile(`NODE_TLS_REJECT_UNAUTHORIZED\s*[:=]\s*["']?0`).MatchString(l) {
			c.add("tls-verify-disabled", f, i+1, opt{noEntry: true})
		}
		for _, m := range httpURLRe.FindAllStringSubmatch(l, -1) {
			host := strings.ToLower(m[1])
			if localHostRe.MatchString(host) || schemaHostRe.MatchString(host) {
				continue
			}
			c.add("plaintext-transport", f, i+1, opt{noEntry: true, title: "URL http:// hacia " + host + " (sin TLS)"})
			break
		}
	}
}

// ---- JWT ----

var jwtOffRe = map[string]*regexp.Regexp{
	langPy:   regexp.MustCompile(`jwt\.decode\([^)]*verify\s*=\s*False|["']verify_signature["']\s*:\s*False|algorithms\s*=\s*\[\s*["']none["']`),
	langJS:   regexp.MustCompile(`algorithms\s*:\s*\[\s*['"]none['"]|\bjwt\.decode\([^)]*\)\s*(?:as\s+\w+\s*)?;?\s*$`),
	langGo:   regexp.MustCompile(`\.ParseUnverified\(|jwt\.UnsafeAllowNoneSignatureType|SigningMethodNone`),
	langJava: regexp.MustCompile(`\.parse\(\s*\w+\s*\)\s*;\s*//?\s*unsigned|Jwts\.parser\(\)(?:\.\w+\([^)]*\))*\.parseClaimsJwt\(|JWT\.decode\(`),
	langCS:   regexp.MustCompile(`ValidateIssuerSigningKey\s*=\s*false|RequireSignedTokens\s*=\s*false|SignatureValidator\s*=`),
}

func (c *repoCtx) jwt(f *file) {
	if re := jwtOffRe[f.Lang]; re != nil {
		for _, m := range re.FindAllStringIndex(f.Code, -1) {
			conf := ca
			if f.Lang == langJS || f.Lang == langJava {
				conf = cm
			}
			c.add("jwt-no-verify", f, f.line(m[0]), opt{conf: conf})
		}
	}
}

// ---- config and exposure ----

var (
	corsStarRe  = regexp.MustCompile(`(?i)Access-Control-Allow-Origin["']?\s*[,:]\s*["']\*["']|AllowedOrigins\s*:\s*\[\]string\{\s*"\*"|AllowOrigins\s*:\s*(?:\[\]string\{\s*)?"\*"|\borigin\s*:\s*(?:['"]\*['"]|true\b)|allow_origins\s*=\s*\[\s*["']\*["']|CORS_ORIGIN_ALLOW_ALL\s*=\s*True|CORS_ALLOW_ALL_ORIGINS\s*=\s*True|AllowAnyOrigin\(\)|SetIsOriginAllowed\(\s*\w+\s*=>\s*true|@CrossOrigin\(\s*(?:origins\s*=\s*)?"\*"|allowedOrigins\(\s*"\*"|allowedOriginPatterns\(\s*"\*"`)
	corsCredRe  = regexp.MustCompile(`(?i)AllowCredentials\s*(?::\s*true|\(\))|allow_credentials\s*=\s*True|credentials\s*:\s*true|allowCredentials\s*(?:=|\()\s*(?:"?true|\))|Access-Control-Allow-Credentials["']?\s*[,:]\s*["']true`)
	debugRe     = regexp.MustCompile(`\bapp\.run\([^)]*\bdebug\s*=\s*True|^\s*DEBUG\s*=\s*True\b|\bFastAPI\([^)]*\bdebug\s*=\s*True|\bapp\.debug\s*=\s*True|\bapp\.config\[\s*["']DEBUG["']\s*\]\s*=\s*True`)
	devPageRe   = regexp.MustCompile(`\bUseDeveloperExceptionPage\(\)`)
	isDevRe     = regexp.MustCompile(`IsDevelopment\(\)|IsEnvironment\(`)
	goErrLeakRe = regexp.MustCompile(`http\.Error\(\s*\w+\s*,\s*(?:err|e)\.Error\(\)|\.Write\(\[\]byte\(\s*(?:err|e)\.Error\(\)\)|\.(?:JSON|String|SendString|Status\(\d+\)\.SendString)\([^)\n]*(?:err|e)\.Error\(\)`)
	clientErrRe = regexp.MustCompile(`StatusBadRequest|StatusUnprocessableEntity|StatusNotFound|StatusConflict|StatusForbidden|StatusUnauthorized|\b4\d\d\b|BadRequest\(|NotFound\(|UnprocessableEntity\(|Conflict\(`)
	logAttrRe   = regexp.MustCompile(`\b(?:slog|zap|zerolog|logrus|log)\.\w+\(`)
	jsErrLeakRe = regexp.MustCompile(`\bres\.(?:status\([^)]*\)\.)?(?:send|json|end)\([^)\n]*\b(?:err|error|e)\.(?:stack|message)\b`)
	pyErrLeakRe = regexp.MustCompile(`traceback\.format_exc\(\)|return\s+(?:jsonify\()?(?:\{[^}\n]*)?str\((?:e|err|ex|exc|error)\)`)
	csErrLeakRe = regexp.MustCompile(`(?:Problem|BadRequest|StatusCode|Content|Ok)\([^)\n]*\b(?:ex|e|exception)\.(?:ToString\(\)|StackTrace|Message)`)
	logCallRe   = regexp.MustCompile(`\b(?:log|logger|logging|slog|console|_logger|Log|LOG|LOGGER|zap|logrus|Logger)\.(?:\w+)\(|\bSystem\.out\.print\w*\(|\bprint\(|\bfmt\.Print\w*\(`)
	maskCallRe  = regexp.MustCompile(`(?i)[\w.]*(?:mask|hide|redact|hash|sanit|obfusc|len|count|present|isset)\w*\([^()]*\)`)
	logSecretRe = regexp.MustCompile(`(?i)^(?:\w+\.)*(?:password|passwd|pwd|secret|client_?secret|api_?key|apikey|access_?token|refresh_?token|token|authorization|auth_?header|private_?key|credentials?)$`)
)

func (c *repoCtx) configExposure(f *file) {
	if !f.mentions("origin", "cors") {
		// no CORS configuration in this file
	} else if m := corsStarRe.FindStringIndex(f.Code); m != nil {
		if corsCredRe.MatchString(f.Code) {
			c.add("cors-wildcard", f, f.line(m[0]), opt{sev: hi, noEntry: true, title: "CORS con cualquier origen y credenciales habilitadas"})
		} else {
			c.add("cors-wildcard", f, f.line(m[0]), opt{sev: lo, noEntry: true})
		}
	}
	if f.Lang == langPy {
		for _, m := range debugRe.FindAllStringIndex(f.Code, -1) {
			c.add("debug-enabled", f, f.line(m[0]), opt{noEntry: true})
		}
	}
	if f.Lang == langCS {
		for _, m := range devPageRe.FindAllStringIndex(f.Code, -1) {
			ln := f.line(m[0])
			if !isDevRe.MatchString(f.span(ln-3, ln)) {
				c.add("debug-enabled", f, ln, opt{noEntry: true, title: "Página de error de desarrollo sin condición de entorno"})
			}
		}
	}
	var leak *regexp.Regexp
	switch f.Lang {
	case langGo:
		leak = goErrLeakRe
	case langJS:
		leak = jsErrLeakRe
	case langPy:
		leak = pyErrLeakRe
	case langCS:
		leak = csErrLeakRe
	}
	if leak != nil {
		for _, m := range leak.FindAllStringIndex(f.Code, -1) {
			ln := f.line(m[0])
			if clientErrRe.MatchString(f.codeLine(ln)) || logAttrRe.MatchString(f.Code[max(0, m[0]-12):m[1]]) {
				continue // 4xx validation messages are for the client; slog attributes are logs
			}
			// Node: res.… is a response object already (often an inline handler).
			if fn, ok := c.funcAt(f.Path, ln); f.Lang == langJS || ok && c.isHandlerOrReached(fn) {
				c.add("error-detail-leak", f, ln, opt{})
			}
		}
	}
	for _, cl := range f.calls(logCallRe) {
		for _, a := range cl.Args {
			if isConst(a) {
				continue
			}
			for _, part := range splitTopOp(maskCallRe.ReplaceAllString(stripStrings(a), " "), '+') {
				for _, tok := range dottedIdentRe.FindAllString(part, -1) {
					if logSecretRe.MatchString(tok) {
						c.add("secret-in-log", f, cl.Line, opt{title: "El log incluye «" + tok + "»"})
						goto next
					}
				}
			}
		}
	next:
	}
}

func (c *repoCtx) isHandlerOrReached(fn model.Function) bool {
	if c.isHandler(fn) {
		return true
	}
	_, ok := c.entryFor(fn.ID)
	return ok
}

// ---- deserialization ----

var (
	deserRe = map[string]*regexp.Regexp{
		langPy:   regexp.MustCompile(`\b(?:pickle|cPickle|dill|shelve)\.loads?\(|\byaml\.(?:unsafe_load|full_load)\(|\bjsonpickle\.decode\(|\bmarshal\.loads\(`),
		langCS:   regexp.MustCompile(`\bBinaryFormatter\b|\bNetDataContractSerializer\b|\bLosFormatter\b|\bSoapFormatter\b|TypeNameHandling\s*=\s*TypeNameHandling\.(?:All|Auto|Objects|Arrays)`),
		langJava: regexp.MustCompile(`\bnew\s+ObjectInputStream\(|\bXMLDecoder\(|\.enableDefaultTyping\(|new\s+XStream\(`),
		langJS:   regexp.MustCompile(`\bunserialize\(|\bfuncster\b|serialize-javascript.*\beval\(`),
	}
	yamlLoadRe   = regexp.MustCompile(`\byaml\.load(?:_all)?\(`)
	safeLoaderRe = regexp.MustCompile(`Loader\s*=\s*(?:yaml\.)?C?(?:Safe|Base)Loader|SafeLoader`)
)

func (c *repoCtx) deserialization(f *file) {
	if re := deserRe[f.Lang]; re != nil {
		if f.Lang != langJS || strings.Contains(f.Code, "node-serialize") {
			for _, m := range re.FindAllStringIndex(f.Code, -1) {
				c.add("unsafe-deserialization", f, f.line(m[0]), opt{})
			}
		}
	}
	if f.Lang == langPy {
		for _, cl := range f.calls(yamlLoadRe) {
			if !safeLoaderRe.MatchString(cl.Text) {
				c.add("unsafe-deserialization", f, cl.Line, opt{title: "yaml.load sin SafeLoader"})
			}
		}
	}
}

var dottedIdentRe = regexp.MustCompile(`[A-Za-z_][\w.]*`)

var identOnlyRe = regexp.MustCompile(`^[A-Za-z_]\w*$`)

// lastAssign returns the right-hand side of the last assignment to v between
// two lines (same line only, a syntactic approximation).
func lastAssign(f *file, from, to int, v string) string {
	re := regexp.MustCompile(`(?:^|[^\w.])` + regexp.QuoteMeta(v) + `\s*(?::=|=)\s*([^=].*)$`)
	rhs := ""
	for l := from; l < to; l++ {
		if m := re.FindStringSubmatch(f.codeLine(l)); m != nil {
			rhs = strings.TrimSuffix(strings.TrimSpace(m[1]), ";")
		}
	}
	return rhs
}
