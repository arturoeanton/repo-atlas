package inspect

import (
	"fmt"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

type ruleCase struct {
	name  string
	files map[string]string
	rule  string
	want  bool
}

func runSecCases(t *testing.T, cases []ruleCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			expect(t, secOf(t, c.files), c.rule, c.want)
		})
	}
}

func TestInjection(t *testing.T) {
	runSecCases(t, []ruleCase{
		{"go sh -c var", map[string]string{"run.go": "package x\nimport \"os/exec\"\nfunc Run(name string) {\n\texec.Command(\"sh\", \"-c\", \"ls \"+name).Run()\n}\n"}, "command-injection", true},
		{"go const", map[string]string{"run.go": "package x\nimport \"os/exec\"\nfunc Run() {\n\texec.Command(\"ls\", \"-la\").Run()\n}\n"}, "command-injection", false},
		{"py shell=True", map[string]string{"a.py": "import subprocess\n\ndef run(host):\n    subprocess.run(\"ping \" + host, shell=True)\n"}, "command-injection", true},
		{"py list no shell", map[string]string{"a.py": "import subprocess\n\ndef run(host):\n    subprocess.run([\"ping\", host])\n"}, "command-injection", false},
		{"py os.system", map[string]string{"a.py": "import os\n\ndef run(host):\n    os.system(f\"ping {host}\")\n"}, "command-injection", true},
		{"js exec template", map[string]string{"a.js": "const { exec } = require('child_process');\nfunction run(h) {\n  exec(`ping ${h}`);\n}\n"}, "command-injection", true},
		{"js regex exec", map[string]string{"a.js": "function run(h) {\n  return /x/.exec(h);\n}\n"}, "command-injection", false},
		{"java ProcessBuilder concat", map[string]string{"A.java": "class A {\n  void run(String h) throws Exception {\n    new ProcessBuilder(\"sh\", \"-c\", \"ping \" + h).start();\n  }\n}\n"}, "command-injection", true},
		{"cs Process.Start concat", map[string]string{"A.cs": "class A {\n  void Run(string h) {\n    Process.Start(\"ping\", \"-c 1 \" + h);\n  }\n}\n"}, "command-injection", true},
		{"cs Process.Start const", map[string]string{"A.cs": "class A {\n  void Run() {\n    Process.Start(\"notepad.exe\");\n  }\n}\n"}, "command-injection", false},
		{"js eval var", map[string]string{"a.js": "function f(code) {\n  return eval(code);\n}\n"}, "code-eval", true},
		{"js eval const", map[string]string{"a.js": "function f() {\n  return eval('1+1');\n}\n"}, "code-eval", false},
		{"py eval var", map[string]string{"a.py": "def f(expr):\n    return eval(expr)\n"}, "code-eval", true},
		{"py literal_eval", map[string]string{"a.py": "import ast\n\ndef f(expr):\n    return ast.literal_eval(expr)\n"}, "code-eval", false},
	})
}

func TestSQLInjectionReusesDatamodel(t *testing.T) {
	files := map[string]string{"app/db.py": "from fastapi import FastAPI\nfrom sqlalchemy import text\napp = FastAPI()\n\n@app.get(\"/s\")\ndef search(name: str):\n    return conn.execute(text(f\"SELECT id FROM users WHERE name = '{name}'\"))\n"}
	f := expect(t, secOf(t, files), "sql-injection", true)
	if f != nil && (f.Entry != "GET /s" || f.Confidence != model.ConfHigh) {
		t.Errorf("entry=%q conf=%q", f.Entry, f.Confidence)
	}
	expect(t, secOf(t, map[string]string{"app/db.py": "from sqlalchemy import text\n\ndef search(name):\n    return conn.execute(text(\"SELECT id FROM users WHERE name = :n\"), {\"n\": name})\n"}), "sql-injection", false)
}

func TestSSRFAndPath(t *testing.T) {
	runSecCases(t, []ruleCase{
		{"go query in url", map[string]string{"h.go": "package x\nimport \"net/http\"\nfunc H(w http.ResponseWriter, r *http.Request) {\n\tresp, _ := http.Get(r.URL.Query().Get(\"u\"))\n\tdefer resp.Body.Close()\n}\n"}, "ssrf", true},
		{"go const url", map[string]string{"h.go": "package x\nimport \"net/http\"\nfunc H(w http.ResponseWriter, r *http.Request) {\n\tresp, _ := http.Get(\"https://api.acme.io/x\")\n\tdefer resp.Body.Close()\n}\n"}, "ssrf", false},
		{"js req.query fetch", map[string]string{"s.js": "const express = require('express');\nconst app = express();\napp.get('/p', async (req, res) => {\n  const r = await fetch(req.query.url);\n  res.send(await r.text());\n});\n"}, "ssrf", true},
		{"py requests request.args", map[string]string{"a.py": "import requests\nfrom flask import request\n\ndef proxy():\n    return requests.get(request.args[\"url\"]).text\n"}, "ssrf", true},
		{"py open request param fastapi", map[string]string{"main.py": "from fastapi import FastAPI\napp = FastAPI()\n\n@app.get(\"/f\")\ndef read(name: str):\n    with open(name) as fh:\n        return fh.read()\n"}, "path-traversal", true},
		{"py open with basename", map[string]string{"main.py": "import os\nfrom fastapi import FastAPI\napp = FastAPI()\n\n@app.get(\"/f\")\ndef read(name: str):\n    safe = os.path.basename(name)\n    with open(safe) as fh:\n        return fh.read()\n"}, "path-traversal", false},
		{"go os.Open query", map[string]string{"h.go": "package x\nimport (\"net/http\"; \"os\")\nfunc H(w http.ResponseWriter, r *http.Request) {\n\tf, _ := os.Open(r.URL.Query().Get(\"f\"))\n\tdefer f.Close()\n}\n"}, "path-traversal", true},
		{"java File PathVariable", map[string]string{"C.java": "class C {\n  @GetMapping(\"/f/{name}\")\n  byte[] get(@PathVariable String name) throws Exception {\n    return java.nio.file.Files.readAllBytes(new File(\"/data/\" + name).toPath());\n  }\n}\n"}, "path-traversal", true},
	})
}

func TestXSS(t *testing.T) {
	runSecCases(t, []ruleCase{
		{"react dangerous var", map[string]string{"N.tsx": "export function N({ html }: { html: string }) {\n  return <div dangerouslySetInnerHTML={{ __html: html }} />;\n}\n"}, "xss", true},
		{"react dangerous sanitized", map[string]string{"N.tsx": "import DOMPurify from 'dompurify';\nexport function N({ html }: { html: string }) {\n  return <div dangerouslySetInnerHTML={{ __html: DOMPurify.sanitize(html) }} />;\n}\n"}, "xss", false},
		{"innerHTML var", map[string]string{"a.js": "function show(el, msg) {\n  el.innerHTML = msg;\n}\n"}, "xss", true},
		{"innerHTML const", map[string]string{"a.js": "function clear(el) {\n  el.innerHTML = '';\n}\n"}, "xss", false},
		{"go template.HTML", map[string]string{"t.go": "package x\nimport \"html/template\"\nfunc F(s string) template.HTML {\n\treturn template.HTML(s)\n}\n"}, "xss", true},
		{"cs Html.Raw", map[string]string{"V.cs": "class V {\n  object F(string s) {\n    return Html.Raw(s);\n  }\n}\n"}, "xss", true},
	})
}

func TestSecrets(t *testing.T) {
	in := secOf(t, map[string]string{
		"config/app.yml":  "aws:\n  key: AKIA2DEMOFAKE7Q4X9ZB\n  doc: AKIAIOSFODNN7EXAMPLE\n",
		"src/settings.py": "DB_PASSWORD = \"s3cr3t-Pa55w0rd\"\nAPI_TOKEN = \"changeme\"\nSECRET_NAME = \"JWT_SECRET\"\n",
		".env.example":    "DB_PASSWORD=${DB_PASSWORD}\n",
		"x_test.go":       "package x\nconst k = \"AKIA2DEMOFAKE7Q4X9ZQ\"\n",
	})
	var kinds []string
	for _, s := range in.AttackSurface.Secrets {
		kinds = append(kinds, s.Kind+"@"+s.Evidence.Path)
		if s.Evidence.Snippet != "" {
			t.Errorf("la superficie no debe llevar snippet: %+v", s)
		}
	}
	if len(kinds) != 2 || kinds[0] != "aws-key@config/app.yml" || kinds[1] != "password@src/settings.py" {
		t.Errorf("secretos: %v", kinds)
	}
	noSecretIn(t, in, "AKIA2DEMOFAKE7Q4X9ZB")
	noSecretIn(t, in, "s3cr3t-Pa55w0rd")
	expect(t, in, "hardcoded-secret", true)
	expect(t, in, "hardcoded-password", true)
	if redact(`password: "hunter22"`) != `password: "«redactado»"` {
		t.Errorf("redact: %s", redact(`password: "hunter22"`))
	}
}

func TestCrypto(t *testing.T) {
	runSecCases(t, []ruleCase{
		{"go md5", map[string]string{"h.go": "package x\nimport \"crypto/md5\"\nfunc Sum(b []byte) [16]byte {\n\treturn md5.Sum(b)\n}\n"}, "weak-hash", true},
		{"go sha256", map[string]string{"h.go": "package x\nimport \"crypto/sha256\"\nfunc Sum(b []byte) [32]byte {\n\treturn sha256.Sum256(b)\n}\n"}, "weak-hash", false},
		{"py md5", map[string]string{"h.py": "import hashlib\n\ndef h(password):\n    return hashlib.md5(password.encode()).hexdigest()\n"}, "weak-hash", true},
		{"java DES", map[string]string{"C.java": "class C {\n  void f() throws Exception {\n    Cipher c = Cipher.getInstance(\"DES/CBC/PKCS5Padding\");\n  }\n}\n"}, "weak-cipher", true},
		{"java AES GCM", map[string]string{"C.java": "class C {\n  void f() throws Exception {\n    Cipher c = Cipher.getInstance(\"AES/GCM/NoPadding\");\n  }\n}\n"}, "weak-cipher", false},
		{"js Math.random token", map[string]string{"t.js": "function newToken() {\n  return Math.random().toString(36);\n}\n"}, "insecure-random", true},
		{"js Math.random animation", map[string]string{"t.js": "function jitter() {\n  return Math.random() * 10;\n}\n"}, "insecure-random", false},
		{"go math/rand token", map[string]string{"t.go": "package x\nimport \"math/rand\"\nfunc NewToken() int {\n\treturn rand.Intn(1000000)\n}\n"}, "insecure-random", true},
		{"go crypto/rand", map[string]string{"t.go": "package x\nimport \"crypto/rand\"\nfunc NewToken(b []byte) {\n\trand.Read(b)\n}\n"}, "insecure-random", false},
		{"bcrypt low", map[string]string{"p.go": "package x\nimport \"golang.org/x/crypto/bcrypt\"\nfunc H(p []byte) ([]byte, error) {\n\treturn bcrypt.GenerateFromPassword(p, 4)\n}\n"}, "bcrypt-low-cost", true},
		{"bcrypt ok", map[string]string{"p.go": "package x\nimport \"golang.org/x/crypto/bcrypt\"\nfunc H(p []byte) ([]byte, error) {\n\treturn bcrypt.GenerateFromPassword(p, 12)\n}\n"}, "bcrypt-low-cost", false},
		{"fixed iv", map[string]string{"c.py": "iv = b\"1234567890abcdef\"\n"}, "hardcoded-iv", true},
	})
}

func TestTransport(t *testing.T) {
	runSecCases(t, []ruleCase{
		{"go skip verify", map[string]string{"c.go": "package x\nimport \"crypto/tls\"\nvar C = &tls.Config{InsecureSkipVerify: true}\n"}, "tls-verify-disabled", true},
		{"go verify on", map[string]string{"c.go": "package x\nimport \"crypto/tls\"\nvar C = &tls.Config{MinVersion: tls.VersionTLS12}\n"}, "tls-verify-disabled", false},
		{"py verify False", map[string]string{"c.py": "import requests\n\ndef f():\n    return requests.get(\"https://x\", verify=False)\n"}, "tls-verify-disabled", true},
		{"js rejectUnauthorized", map[string]string{"c.js": "const agent = new https.Agent({ rejectUnauthorized: false });\n"}, "tls-verify-disabled", true},
		{"cs callback true", map[string]string{"C.cs": "class C {\n  HttpClient F() {\n    var h = new HttpClientHandler { ServerCertificateCustomValidationCallback = (m, c, ch, e) => true };\n    return new HttpClient(h);\n  }\n}\n"}, "tls-verify-disabled", true},
		{"cs callback validates", map[string]string{"C.cs": "class C {\n  HttpClient F() {\n    var h = new HttpClientHandler { ServerCertificateCustomValidationCallback = (m, c, ch, e) => e == SslPolicyErrors.None };\n    return new HttpClient(h);\n  }\n}\n"}, "tls-verify-disabled", false},
		{"config http service", map[string]string{"deploy/app.yaml": "env:\n  - name: BILLING_URL\n    value: http://billing.prod.svc:8080\n"}, "plaintext-transport", true},
		{"config localhost", map[string]string{"deploy/app.yaml": "env:\n  - name: BILLING_URL\n    value: http://localhost:8080\n"}, "plaintext-transport", false},
	})
}

func TestAuthSurface(t *testing.T) {
	// FastAPI without dependencies: unauthenticated; POST is medium.
	in := secOf(t, map[string]string{"main.py": "from fastapi import FastAPI\napp = FastAPI()\n\n@app.post(\"/orders\")\ndef create(item: str):\n    return {}\n\n@app.get(\"/health\")\ndef health():\n    return {}\n"})
	f := expect(t, in, "unauthenticated-endpoint", true)
	if f != nil && (f.Severity != model.SevMedium || f.Entry != "POST /orders") {
		t.Errorf("unauth: %+v", f)
	}
	if len(in.AttackSurface.Unauthenticated) != 1 {
		t.Errorf("health no debería contar: %+v", in.AttackSurface.Unauthenticated)
	}
	// FastAPI with Depends(get_current_user): authenticated.
	in = secOf(t, map[string]string{"main.py": "from fastapi import FastAPI, Depends\napp = FastAPI()\n\n@app.post(\"/orders\")\ndef create(item: str, user=Depends(get_current_user)):\n    return {}\n"})
	expect(t, in, "unauthenticated-endpoint", false)
	// Go chi with a global auth middleware that exempts /public/.
	files := map[string]string{
		"main.go": "package main\nimport (\"net/http\"; \"github.com/go-chi/chi/v5\")\nfunc main() {\n\tr := chi.NewRouter()\n\tr.Use(Auth)\n\tr.Post(\"/v1/items\", create)\n\tr.Get(\"/public/info\", info)\n\thttp.ListenAndServe(\":8080\", r)\n}\n",
		"mw.go":   "package main\nimport (\"net/http\"; \"strings\")\nfunc Auth(next http.Handler) http.Handler {\n\treturn http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {\n\t\tif strings.HasPrefix(r.URL.Path, \"/public/\") {\n\t\t\tnext.ServeHTTP(w, r)\n\t\t\treturn\n\t\t}\n\t\t_ = strings.TrimPrefix(r.Header.Get(\"Authorization\"), \"Bearer \")\n\t\tnext.ServeHTTP(w, r)\n\t})\n}\n",
		"h.go":    "package main\nimport \"net/http\"\nfunc create(w http.ResponseWriter, r *http.Request) {}\nfunc info(w http.ResponseWriter, r *http.Request) {}\n",
	}
	in = secOf(t, files)
	auth := map[string]string{}
	for _, p := range in.AttackSurface.PublicEntries {
		auth[p.Trigger] = p.Auth
	}
	if auth["POST /v1/items"] != "jwt" || auth["GET /public/info"] != AuthNone {
		t.Errorf("auth: %v", auth)
	}
	// Nest with @UseGuards on the class.
	in = secOf(t, map[string]string{"u.controller.ts": "import { Controller, Post, UseGuards } from '@nestjs/common';\n@UseGuards(JwtAuthGuard)\n@Controller('u')\nexport class U {\n  @Post()\n  create() { return 1; }\n}\n"})
	expect(t, in, "unauthenticated-endpoint", false)
	// ASP.NET [AllowAnonymous] on a POST.
	in = secOf(t, map[string]string{"C.cs": "[ApiController]\n[Authorize]\n[Route(\"v1/x\")]\npublic class XController : ControllerBase {\n  [HttpPost]\n  [AllowAnonymous]\n  public IActionResult Create(string v) { return Ok(); }\n  [HttpGet]\n  public IActionResult List() { return Ok(); }\n}\n"})
	expect(t, in, "anonymous-mutation", true)
	for _, p := range in.AttackSurface.PublicEntries {
		if p.Trigger == "GET /v1/x" && p.Auth == AuthNone {
			t.Errorf("[Authorize] de la clase no se tuvo en cuenta: %+v", p)
		}
	}
}

func TestJWTConfigDeser(t *testing.T) {
	runSecCases(t, []ruleCase{
		{"py jwt verify False", map[string]string{"a.py": "import jwt\n\ndef user(t):\n    return jwt.decode(t, options={\"verify_signature\": False})\n"}, "jwt-no-verify", true},
		{"py jwt ok", map[string]string{"a.py": "import jwt\n\ndef user(t, k):\n    return jwt.decode(t, k, algorithms=[\"HS256\"])\n"}, "jwt-no-verify", false},
		{"go ParseUnverified", map[string]string{"a.go": "package x\nfunc F(p *Parser, s string) {\n\tp.ParseUnverified(s, nil)\n}\n"}, "jwt-no-verify", true},
		{"cors star creds", map[string]string{"s.js": "app.use(cors({ origin: '*', credentials: true }));\n"}, "cors-wildcard", true},
		{"cors list", map[string]string{"s.js": "app.use(cors({ origin: ['https://acme.io'] }));\n"}, "cors-wildcard", false},
		{"flask debug", map[string]string{"a.py": "from flask import Flask\napp = Flask(__name__)\napp.run(host=\"0.0.0.0\", debug=True)\n"}, "debug-enabled", true},
		{"flask no debug", map[string]string{"a.py": "import os\nfrom flask import Flask\napp = Flask(__name__)\napp.run(debug=os.getenv(\"DEBUG\") == \"1\")\n"}, "debug-enabled", false},
		{"cs dev page", map[string]string{"Program.cs": "var app = builder.Build();\napp.UseDeveloperExceptionPage();\n"}, "debug-enabled", true},
		{"cs dev page guarded", map[string]string{"Program.cs": "var app = builder.Build();\nif (app.Environment.IsDevelopment())\n{\n    app.UseDeveloperExceptionPage();\n}\n"}, "debug-enabled", false},
		{"log password", map[string]string{"a.py": "import logging\n\ndef login(user, password):\n    logging.info(\"login %s %s\", user, password)\n"}, "secret-in-log", true},
		{"log user", map[string]string{"a.py": "import logging\n\ndef login(user, password):\n    logging.info(\"login %s\", user)\n"}, "secret-in-log", false},
		{"go err to client", map[string]string{"h.go": "package x\nimport \"net/http\"\nfunc H(w http.ResponseWriter, r *http.Request) {\n\terr := do()\n\tif err != nil {\n\t\thttp.Error(w, err.Error(), 500)\n\t}\n}\n"}, "error-detail-leak", true},
		{"go generic error", map[string]string{"h.go": "package x\nimport \"net/http\"\nfunc H(w http.ResponseWriter, r *http.Request) {\n\terr := do()\n\tif err != nil {\n\t\thttp.Error(w, \"error interno\", 500)\n\t}\n}\n"}, "error-detail-leak", false},
		{"pickle", map[string]string{"a.py": "import pickle\n\ndef load(b):\n    return pickle.loads(b)\n"}, "unsafe-deserialization", true},
		{"yaml safe", map[string]string{"a.py": "import yaml\n\ndef load(s):\n    return yaml.load(s, Loader=yaml.SafeLoader)\n"}, "unsafe-deserialization", false},
		{"yaml unsafe", map[string]string{"a.py": "import yaml\n\ndef load(s):\n    return yaml.load(s)\n"}, "unsafe-deserialization", true},
		{"cs BinaryFormatter", map[string]string{"A.cs": "class A {\n  object F(Stream s) {\n    return new BinaryFormatter().Deserialize(s);\n  }\n}\n"}, "unsafe-deserialization", true},
		{"java ObjectInputStream", map[string]string{"A.java": "class A {\n  Object f(InputStream in) throws Exception {\n    return new ObjectInputStream(in).readObject();\n  }\n}\n"}, "unsafe-deserialization", true},
	})
}

func TestSkipsTestAndSampleFiles(t *testing.T) {
	in := secOf(t, map[string]string{
		"a_test.go":        "package x\nimport \"crypto/tls\"\nvar C = &tls.Config{InsecureSkipVerify: true}\n",
		"examples/main.go": "package main\nimport \"crypto/tls\"\nvar C = &tls.Config{InsecureSkipVerify: true}\n",
		"gen.go":           "// Code generated by protoc. DO NOT EDIT.\npackage x\nimport \"crypto/tls\"\nvar C = &tls.Config{InsecureSkipVerify: true}\n",
	})
	if len(in.Findings) != 0 {
		t.Errorf("tests, ejemplos y generados no se analizan: %v", rulesOf(in))
	}
	if in.Summary.Score != nil {
		t.Errorf("sin código el score es null")
	}
}

func TestScoreAndFilter(t *testing.T) {
	fs := []Finding{{Rule: "a", Severity: model.SevHigh}, {Rule: "b", Severity: model.SevMedium}}
	for i := 0; i < 30; i++ {
		fs = append(fs, Finding{Rule: fmt.Sprint("low", i), Severity: model.SevLow})
	}
	if s := Score(fs); s != 100-8-4-LowCap {
		t.Errorf("score = %d", s)
	}
	// One rule repeated 25 times weighs at most RuleCap findings; low confidence counts half.
	var rep []Finding
	for i := 0; i < 25; i++ {
		rep = append(rep, Finding{Rule: "unauthenticated-endpoint", Severity: model.SevMedium, Confidence: model.ConfMedium})
	}
	rep = append(rep, Finding{Rule: "ssrf", Severity: model.SevMedium, Confidence: model.ConfLow})
	if s := Score(rep); s != 100-RuleCap*PenaltyMedium-PenaltyMedium/2 {
		t.Errorf("score con tope por regla = %d", s)
	}
	in := secOf(t, map[string]string{"a.py": "import pickle\n\ndef load(b):\n    return pickle.loads(b)\n"})
	if len(in.Findings) == 0 || in.Summary.Score == nil {
		t.Fatalf("%+v", in.Summary)
	}
	hidden := in.Filter(func(string) bool { return false })
	if len(hidden.Findings) != 0 || hidden.Summary.Total != 0 || hidden.Summary.Score != nil || hidden.Findings == nil {
		t.Errorf("filtro: %+v", hidden)
	}
	var empty Inspection
	empty.Normalize(KindQuality)
	if empty.Kind != KindQuality || empty.Findings == nil || empty.AttackSurface.Secrets == nil || len(empty.Categories) == 0 {
		t.Errorf("normalize: %+v", empty)
	}
}
