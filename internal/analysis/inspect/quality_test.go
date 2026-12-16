package inspect

import (
	"fmt"
	"strings"
	"testing"
)

func runQualCases(t *testing.T, cases []ruleCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			expect(t, qualOf(t, c.files), c.rule, c.want)
		})
	}
}

func TestErrorHandling(t *testing.T) {
	runQualCases(t, []ruleCase{
		{"go blank Atoi", map[string]string{"a.go": "package x\nimport \"strconv\"\nfunc F(s string) int {\n\tn, _ := strconv.Atoi(s)\n\treturn n\n}\n"}, "ignored-error", true},
		{"go checked Atoi", map[string]string{"a.go": "package x\nimport \"strconv\"\nfunc F(s string) (int, error) {\n\tn, err := strconv.Atoi(s)\n\treturn n, err\n}\n"}, "ignored-error", false},
		{"go _ = Unmarshal", map[string]string{"a.go": "package x\nimport \"encoding/json\"\nfunc F(b []byte, v any) {\n\t_ = json.Unmarshal(b, v)\n}\n"}, "ignored-error", true},
		{"java empty catch", map[string]string{"A.java": "class A {\n  void f() {\n    try { g(); } catch (Exception e) {}\n  }\n}\n"}, "empty-catch", true},
		{"java catch logs", map[string]string{"A.java": "class A {\n  void f() {\n    try { g(); } catch (Exception e) { log.warn(\"x\", e); }\n  }\n}\n"}, "empty-catch", false},
		{"cs empty catch", map[string]string{"A.cs": "class A {\n  void F() {\n    try { G(); }\n    catch\n    {\n    }\n  }\n}\n"}, "empty-catch", true},
		{"js empty catch", map[string]string{"a.ts": "export function f() {\n  try { g(); } catch (e) {}\n}\n"}, "empty-catch", true},
		{"py except pass", map[string]string{"a.py": "def f():\n    try:\n        g()\n    except Exception:\n        pass\n"}, "empty-catch", true},
		{"py except logs", map[string]string{"a.py": "def f():\n    try:\n        g()\n    except Exception as e:\n        log.warning(e)\n"}, "empty-catch", false},
		{"py bare except", map[string]string{"a.py": "def f():\n    try:\n        g()\n    except:\n        raise\n"}, "bare-except", true},
		{"go panic lib", map[string]string{"lib/a.go": "package lib\nfunc F(x int) {\n\tif x < 0 {\n\t\tpanic(\"neg\")\n\t}\n}\n"}, "panic-in-library", true},
		{"go panic Must", map[string]string{"lib/a.go": "package lib\nfunc MustF(x int) {\n\tif x < 0 {\n\t\tpanic(\"neg\")\n\t}\n}\n"}, "panic-in-library", false},
	})
}

func TestResources(t *testing.T) {
	runQualCases(t, []ruleCase{
		{"go body not closed", map[string]string{"a.go": "package x\nimport (\"io\"; \"net/http\")\nfunc F() ([]byte, error) {\n\tresp, err := http.Get(\"https://x\")\n\tif err != nil {\n\t\treturn nil, err\n\t}\n\treturn io.ReadAll(resp.Body)\n}\n"}, "unclosed-resource", true},
		{"go body closed", map[string]string{"a.go": "package x\nimport (\"io\"; \"net/http\")\nfunc F() ([]byte, error) {\n\tresp, err := http.Get(\"https://x\")\n\tif err != nil {\n\t\treturn nil, err\n\t}\n\tdefer resp.Body.Close()\n\treturn io.ReadAll(resp.Body)\n}\n"}, "unclosed-resource", false},
		{"go file returned", map[string]string{"a.go": "package x\nimport \"os\"\nfunc F(p string) (*os.File, error) {\n\tf, err := os.Open(p)\n\treturn f, err\n}\n"}, "unclosed-resource", false},
		{"py open no with", map[string]string{"a.py": "def f(p):\n    fh = open(p)\n    return fh.read()\n"}, "unclosed-resource", true},
		{"py with open", map[string]string{"a.py": "def f(p):\n    with open(p) as fh:\n        return fh.read()\n"}, "unclosed-resource", false},
		{"java try-with-resources", map[string]string{"A.java": "class A {\n  String f(String p) throws Exception {\n    try (BufferedReader r = new BufferedReader(new FileReader(p))) {\n      return r.readLine();\n    }\n  }\n}\n"}, "unclosed-resource", false},
		{"java no close", map[string]string{"A.java": "class A {\n  String f(String p) throws Exception {\n    BufferedReader r = new BufferedReader(new FileReader(p));\n    return r.readLine();\n  }\n}\n"}, "unclosed-resource", true},
		{"cs using", map[string]string{"A.cs": "class A {\n  void F(string cs) {\n    using var c = new SqlConnection(cs);\n    c.Open();\n  }\n}\n"}, "unclosed-resource", false},
		{"cs no using", map[string]string{"A.cs": "class A {\n  void F(string cs) {\n    var c = new SqlConnection(cs);\n    c.Open();\n  }\n}\n"}, "unclosed-resource", true},
	})
}

func TestConcurrency(t *testing.T) {
	runQualCases(t, []ruleCase{
		{"defer in loop", map[string]string{"a.go": "package x\nimport \"os\"\nfunc F(ps []string) {\n\tfor _, p := range ps {\n\t\tf, _ := os.Open(p)\n\t\tdefer f.Close()\n\t}\n}\n"}, "defer-in-loop", true},
		{"defer in closure in loop", map[string]string{"a.go": "package x\nimport \"os\"\nfunc F(ps []string) {\n\tfor _, p := range ps {\n\t\tfunc() {\n\t\t\tf, _ := os.Open(p)\n\t\t\tdefer f.Close()\n\t\t}()\n\t}\n}\n"}, "defer-in-loop", false},
		{"goroutine without lifecycle", map[string]string{"a.go": "package x\nfunc F() {\n\tgo func() {\n\t\twork()\n\t}()\n}\n"}, "goroutine-leak", true},
		{"goroutine with wg", map[string]string{"a.go": "package x\nimport \"sync\"\nfunc F(wg *sync.WaitGroup) {\n\twg.Add(1)\n\tgo func() {\n\t\tdefer wg.Done()\n\t\twork()\n\t}()\n}\n"}, "goroutine-leak", false},
		{"loop var capture old go", map[string]string{"go.mod": "module x\n\ngo 1.20\n", "a.go": "package x\nimport \"sync\"\nfunc F(xs []int, wg *sync.WaitGroup) {\n\tfor _, v := range xs {\n\t\tgo func() {\n\t\t\tdefer wg.Done()\n\t\t\tuse(v)\n\t\t}()\n\t}\n}\n"}, "loop-var-capture", true},
		{"loop var capture new go", map[string]string{"go.mod": "module x\n\ngo 1.22\n", "a.go": "package x\nimport \"sync\"\nfunc F(xs []int, wg *sync.WaitGroup) {\n\tfor _, v := range xs {\n\t\tgo func() {\n\t\t\tdefer wg.Done()\n\t\t\tuse(v)\n\t\t}()\n\t}\n}\n"}, "loop-var-capture", false},
		{"map write in goroutine", map[string]string{"a.go": "package x\nfunc F(m map[string]int, ctx Ctx) {\n\tgo func() {\n\t\tm[\"a\"] = 1\n\t\t_ = ctx\n\t}()\n}\n"}, "goroutine-map-write", true},
	})
}

func TestPerformance(t *testing.T) {
	runQualCases(t, []ruleCase{
		{"py query in loop", map[string]string{"a.py": "def f(conn, ids):\n    for i in ids:\n        conn.execute(\"SELECT * FROM t WHERE id = %s\", (i,))\n"}, "n-plus-one", true},
		{"py query once", map[string]string{"a.py": "def f(conn, ids):\n    conn.execute(\"SELECT * FROM t WHERE id = ANY(%s)\", (ids,))\n"}, "n-plus-one", false},
		{"go regexp in loop", map[string]string{"a.go": "package x\nimport \"regexp\"\nfunc F(xs []string) {\n\tfor _, x := range xs {\n\t\tregexp.MustCompile(x)\n\t}\n}\n"}, "regex-in-loop", true},
		{"go regexp outside", map[string]string{"a.go": "package x\nimport \"regexp\"\nvar re = regexp.MustCompile(`x`)\nfunc F(xs []string) {\n\tfor _, x := range xs {\n\t\tre.MatchString(x)\n\t}\n}\n"}, "regex-in-loop", false},
		{"java concat loop", map[string]string{"A.java": "class A {\n  String f(java.util.List<String> xs) {\n    String out = \"\";\n    for (String x : xs) {\n      out += x;\n    }\n    return out;\n  }\n}\n"}, "string-concat-loop", true},
	})
}

func TestBugs(t *testing.T) {
	runQualCases(t, []ruleCase{
		{"js loose null", map[string]string{"a.ts": "export function f(x: any) {\n  if (x == null) return 1;\n  return 0;\n}\n"}, "loose-equality", true},
		{"js strict", map[string]string{"a.ts": "export function f(x: any) {\n  if (x === null) return 1;\n  return 0;\n}\n"}, "loose-equality", false},
		{"js assign in if", map[string]string{"a.js": "function f(a, b) {\n  if (a = b) return 1;\n}\n"}, "assign-in-condition", true},
		{"py mutable default", map[string]string{"a.py": "def f(xs=[]):\n    xs.append(1)\n    return xs\n"}, "mutable-default", true},
		{"py None default", map[string]string{"a.py": "def f(xs=None):\n    return xs or []\n"}, "mutable-default", false},
		{"py is literal", map[string]string{"a.py": "def f(x):\n    return x is 1\n"}, "is-literal", true},
		{"py == None", map[string]string{"a.py": "def f(x):\n    return x == None\n"}, "eq-none", true},
		{"py is None", map[string]string{"a.py": "def f(x):\n    return x is None\n"}, "eq-none", false},
		{"float eq", map[string]string{"a.go": "package x\nfunc F(x float64) bool {\n\treturn x == 0.1\n}\n"}, "float-equality", true},
		{"unreachable", map[string]string{"a.go": "package x\nfunc F() int {\n\treturn 1\n\tprintln(\"x\")\n}\n"}, "unreachable-code", true},
		{"reachable", map[string]string{"a.go": "package x\nfunc F(a bool) int {\n\tif a {\n\t\treturn 1\n\t}\n\treturn 2\n}\n"}, "unreachable-code", false},
		{"go type assertion handler", map[string]string{"a.go": "package x\nimport \"net/http\"\nfunc H(w http.ResponseWriter, r *http.Request) {\n\tu := r.Context().Value(\"u\").(string)\n\t_ = u\n}\n"}, "unchecked-type-assertion", true},
	})
}

func TestSmells(t *testing.T) {
	long := "package x\nfunc F() {\n" + strings.Repeat("\tprintln(1)\n", 90) + "}\n"
	deep := "package x\nfunc F(a bool) {\n\tif a {\n\t\tfor {\n\t\t\tif a {\n\t\t\t\tfor {\n\t\t\t\t\tif a {\n\t\t\t\t\t\tprintln(1)\n\t\t\t\t\t}\n\t\t\t\t}\n\t\t\t}\n\t\t}\n\t}\n}\n"
	var todos strings.Builder
	todos.WriteString("package x\n")
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&todos, "// TODO: tarea %d\n", i)
	}
	runQualCases(t, []ruleCase{
		{"long function", map[string]string{"a.go": long}, "long-function", true},
		{"short function", map[string]string{"a.go": "package x\nfunc F() {\n\tprintln(1)\n}\n"}, "long-function", false},
		{"deep nesting", map[string]string{"a.go": deep}, "deep-nesting", true},
		{"too many params", map[string]string{"a.py": "def f(a, b, c, d, e, g, h):\n    return a\n"}, "too-many-params", true},
		{"few params", map[string]string{"a.py": "def f(a, b):\n    return a\n"}, "too-many-params", false},
		{"todo", map[string]string{"a.go": "package x\n// TODO: borrar\nfunc F() {}\n"}, "todo-comment", true},
		{"todo in string", map[string]string{"a.go": "package x\nvar s = \"TODO list\"\n"}, "todo-comment", false},
		{"console.log", map[string]string{"src/a.ts": "export function f() {\n  console.log('x');\n}\n"}, "debug-print", true},
		{"println in cmd", map[string]string{"cmd/tool/main.go": "package main\nimport \"fmt\"\nfunc main() {\n\tfmt.Println(1)\n}\n"}, "debug-print", false},
	})
	in := qualOf(t, map[string]string{"a.go": todos.String()})
	n := 0
	for _, f := range in.Findings {
		if f.Rule == "todo-comment" {
			n++
		}
	}
	if n != 20 {
		t.Errorf("TODO con tope 20: %d", n)
	}
	// Complexity: reuses the findings rule (same evidence, no new detector).
	var b strings.Builder
	b.WriteString("package x\nfunc F(x int) int {\n")
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&b, "\tif x == %d {\n\t\treturn %d\n\t}\n", i, i)
	}
	b.WriteString("\treturn 0\n}\n")
	in = qualOf(t, map[string]string{"a.go": b.String()})
	if f := expect(t, in, "high-complexity", true); f != nil && (len(f.Related) == 0 || f.Evidence.Line != 2) {
		t.Errorf("complejidad: %+v", f)
	}
}
