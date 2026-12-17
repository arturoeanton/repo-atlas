// Package symbols is stage 3 of the pipeline: it parses source files with
// tree-sitter and reduces them to language-neutral facts (functions, calls,
// annotations, imports, enums, constants and classes).
package symbols

import (
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	tskt "github.com/tree-sitter-grammars/tree-sitter-kotlin/bindings/go"
	sitter "github.com/tree-sitter/go-tree-sitter"
	tscs "github.com/tree-sitter/tree-sitter-c-sharp/bindings/go"
	tsgo "github.com/tree-sitter/tree-sitter-go/bindings/go"
	tsjava "github.com/tree-sitter/tree-sitter-java/bindings/go"
	tsjs "github.com/tree-sitter/tree-sitter-javascript/bindings/go"
	tspy "github.com/tree-sitter/tree-sitter-python/bindings/go"
	tsts "github.com/tree-sitter/tree-sitter-typescript/bindings/go"

	"github.com/arturoeanton/repo-atlas/internal/analysis/queries"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols/dartgrammar"
)

// Lang describes how to parse one language.
type Lang struct {
	Name      string // display name: Go, Java, C#, Python, TypeScript, JavaScript
	QueryDir  string
	language  *sitter.Language
	query     *sitter.Query
	Decisions map[string]bool // node kinds that add 1 to cyclomatic complexity
	BoolOps   map[string]bool // node kinds whose operator child may be && / ||
	Strings   map[string]bool
	Idents    map[string]bool
	FuncKinds map[string]bool
	ClassKind map[string]bool
}

var (
	langsOnce sync.Once
	langs     map[string]*Lang // by key: go, java, kotlin, csharp, python, typescript, tsx, javascript
	langsErr  error
)

func set(xs ...string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

func initLangs() {
	defs := []struct {
		key, name, dir string
		lang           func() *sitter.Language
		decisions      []string
		boolops        []string
		strs           []string
		idents         []string
		funcs          []string
		classes        []string
	}{
		{"go", "Go", "go", func() *sitter.Language { return sitter.NewLanguage(tsgo.Language()) },
			[]string{"if_statement", "for_statement", "expression_case", "type_case", "communication_case"},
			[]string{"binary_expression"},
			[]string{"interpreted_string_literal", "raw_string_literal"},
			[]string{"identifier", "selector_expression", "field_identifier"},
			[]string{"function_declaration", "method_declaration", "func_literal"},
			[]string{"type_spec"}},
		{"java", "Java", "java", func() *sitter.Language { return sitter.NewLanguage(tsjava.Language()) },
			[]string{"if_statement", "for_statement", "enhanced_for_statement", "while_statement", "do_statement", "catch_clause", "ternary_expression", "switch_label"},
			[]string{"binary_expression"},
			[]string{"string_literal"},
			[]string{"identifier", "field_access", "scoped_identifier"},
			[]string{"method_declaration", "constructor_declaration"},
			[]string{"class_declaration", "interface_declaration", "enum_declaration"}},
		{"kotlin", "Kotlin", "kotlin", func() *sitter.Language { return sitter.NewLanguage(tskt.Language()) },
			[]string{"if_expression", "for_statement", "while_statement", "do_while_statement", "catch_block", "when_entry"},
			[]string{"conjunction_expression", "disjunction_expression"},
			[]string{"string_literal"},
			[]string{"identifier", "navigation_expression"},
			[]string{"function_declaration"},
			[]string{"class_declaration", "object_declaration"}},
		{"csharp", "C#", "csharp", func() *sitter.Language { return sitter.NewLanguage(tscs.Language()) },
			[]string{"if_statement", "for_statement", "foreach_statement", "while_statement", "do_statement", "catch_clause", "conditional_expression", "switch_section", "switch_expression_arm"},
			[]string{"binary_expression"},
			[]string{"string_literal", "verbatim_string_literal", "raw_string_literal", "interpolated_string_expression"},
			[]string{"identifier", "member_access_expression", "qualified_name"},
			[]string{"method_declaration", "constructor_declaration", "local_function_statement"},
			[]string{"class_declaration", "interface_declaration", "record_declaration", "struct_declaration"}},
		{"python", "Python", "python", func() *sitter.Language { return sitter.NewLanguage(tspy.Language()) },
			[]string{"if_statement", "elif_clause", "for_statement", "while_statement", "except_clause", "conditional_expression", "case_clause", "boolean_operator"},
			nil,
			[]string{"string"},
			[]string{"identifier", "attribute"},
			[]string{"function_definition"},
			[]string{"class_definition"}},
		{"typescript", "TypeScript", "typescript", func() *sitter.Language { return sitter.NewLanguage(tsts.LanguageTypescript()) },
			[]string{"if_statement", "for_statement", "for_in_statement", "while_statement", "do_statement", "catch_clause", "ternary_expression", "switch_case"},
			[]string{"binary_expression"},
			[]string{"string", "template_string"},
			[]string{"identifier", "member_expression", "property_identifier"},
			[]string{"function_declaration", "method_definition", "arrow_function", "function_expression"},
			[]string{"class_declaration", "interface_declaration"}},
		{"tsx", "TypeScript", "typescript", func() *sitter.Language { return sitter.NewLanguage(tsts.LanguageTSX()) },
			[]string{"if_statement", "for_statement", "for_in_statement", "while_statement", "do_statement", "catch_clause", "ternary_expression", "switch_case"},
			[]string{"binary_expression"},
			[]string{"string", "template_string"},
			[]string{"identifier", "member_expression", "property_identifier"},
			[]string{"function_declaration", "method_definition", "arrow_function", "function_expression"},
			[]string{"class_declaration", "interface_declaration"}},
		{"javascript", "JavaScript", "javascript", func() *sitter.Language { return sitter.NewLanguage(tsjs.Language()) },
			[]string{"if_statement", "for_statement", "for_in_statement", "while_statement", "do_statement", "catch_clause", "ternary_expression", "switch_case"},
			[]string{"binary_expression"},
			[]string{"string", "template_string"},
			[]string{"identifier", "member_expression", "property_identifier"},
			[]string{"function_declaration", "method_definition", "arrow_function", "function_expression"},
			[]string{"class_declaration"}},
	}
	langs = map[string]*Lang{}
	for _, d := range defs {
		src, err := queries.Load(d.dir)
		if err != nil {
			langsErr = err
			return
		}
		l := d.lang()
		q, qerr := sitter.NewQuery(l, src)
		if qerr != nil {
			langsErr = qerr
			return
		}
		langs[d.key] = &Lang{
			Name: d.name, QueryDir: d.dir, language: l, query: q,
			Decisions: set(d.decisions...), BoolOps: set(d.boolops...), Strings: set(d.strs...),
			Idents: set(d.idents...), FuncKinds: set(d.funcs...), ClassKind: set(d.classes...),
		}
	}
	// Dart has no query: its tree is walked (see dart.go).
	langs["dart"] = &Lang{
		Name: "Dart", QueryDir: "dart", language: sitter.NewLanguage(dartgrammar.Language()),
		Decisions: set("if_statement", "for_statement", "while_statement", "do_statement", "catch_clause", "conditional_expression",
			"switch_statement_case", "switch_expression_case", "if_null_expression", "logical_and_expression", "logical_or_expression", "if_element", "for_element"),
		BoolOps: set(), Strings: set("string_literal"), Idents: set("identifier"),
		FuncKinds: set("function_signature", "getter_signature", "setter_signature", "constructor_signature", "factory_constructor_signature"),
		ClassKind: set("class_definition", "mixin_declaration", "extension_declaration", "enum_declaration"),
	}
}

// LangKeyForPath returns the parser key for a file, or "" if unsupported.
func LangKeyForPath(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return "go"
	case ".java":
		return "java"
	case ".kt", ".kts":
		return "kotlin"
	case ".cs":
		return "csharp"
	case ".dart":
		return "dart"
	case ".py":
		return "python"
	case ".ts", ".mts", ".cts":
		if strings.HasSuffix(path, ".d.ts") {
			return ""
		}
		return "typescript"
	case ".tsx":
		return "tsx"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript"
	}
	return ""
}

// GetLang returns the language config for a key.
func GetLang(key string) (*Lang, error) {
	langsOnce.Do(initLangs)
	if langsErr != nil {
		return nil, langsErr
	}
	return langs[key], nil
}

var (
	generatedPathRe = regexp.MustCompile(`(?i)(\.pb\.go|\.pb\.gw\.go|_pb2(_grpc)?\.pyi?|_grpc_pb\.(js|d\.ts)|_pb\.(js|d\.ts)|\.g\.cs|\.designer\.cs|grpc\.java|outerclass\.java|\.generated\.\w+|\.gen\.(go|ts|js)|\.(g|freezed|gr|pb|pbenum|pbgrpc|pbjson|mocks|chopper|config)\.dart)$`)
	generatedHeadRe = regexp.MustCompile(`(?i)(code generated .* do not edit|@generated|<auto-generated|autogenerated file|this file (was|is) (automatically |auto-)?generated|generated by the (protocol buffer|grpc) |generated by the grpc)`)
)

// IsGenerated reports whether a file is the output of a code generator
// (protobuf and gRPC stubs, designers, OpenAPI clients): by its name, or by
// the header generators write. Generated code declares what exists; it is
// not where the program calls or serves anything.
func IsGenerated(p string, src []byte) bool {
	if generatedPathRe.MatchString(p) {
		return true
	}
	return generatedHeadRe.Match(src[:min(len(src), 800)])
}

// IsTestPath reports whether a path looks like a test file.
func IsTestPath(p string) bool {
	lp := strings.ToLower(filepath.ToSlash(p))
	base := filepath.Base(lp)
	switch {
	case strings.HasSuffix(base, "_test.go"),
		strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py"),
		strings.HasSuffix(base, "_test.py"),
		strings.HasSuffix(base, "_test.dart"),
		strings.Contains(base, ".test."), strings.Contains(base, ".spec."),
		strings.HasSuffix(base, "test.java"), strings.HasSuffix(base, "tests.java"),
		strings.HasSuffix(base, "tests.cs"), strings.HasSuffix(base, "test.cs"):
		return true
	}
	if strings.Contains(lp, "/src/test/") || strings.HasPrefix(lp, "src/test/") ||
		strings.Contains(lp, "/tests/") || strings.HasPrefix(lp, "tests/") ||
		strings.Contains(lp, "/__tests__/") || strings.Contains(lp, ".tests/") {
		return true
	}
	// .NET test projects: Acme.Tests.Catalog/, Billing.UnitTests/,
	// Api.IntegrationTests/, Foo.Test/.
	dirs := strings.Split(lp, "/")
	for _, d := range dirs[:len(dirs)-1] {
		if dotNetTestDirRe.MatchString(d) {
			return true
		}
	}
	return false
}

var dotNetTestDirRe = regexp.MustCompile(`\.(?:unit|integration|functional|acceptance|component|e2e|end2end|architecture)?tests?(?:\.|$)`)

// TSLanguage is the tree-sitter grammar of the language (for packages that
// walk the syntax tree themselves, e.g. the class diagram).
func (l *Lang) TSLanguage() *sitter.Language { return l.language }
