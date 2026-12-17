// Package tsindex reads what each call of a TypeScript/JavaScript repo
// binds to, as the TypeScript compiler resolves it (tools/tsindex).
//
// The tool only reads the repo: nothing of it is executed, installed or
// built. It is optional: without Node or without the tool the analysis
// falls back to names.
package tsindex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/gitexec"
)

// Decl is the declaration a call binds to, in the repo.
type Decl struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Name string `json:"name"`
	// Body: the declaration has code (a function, a method, a function
	// value); false for a signature of an interface, a parameter, a variable.
	Body bool `json:"body,omitempty"`
	// Owner is the class or interface that declares it.
	Owner     string `json:"owner,omitempty"`
	OwnerKind string `json:"owner_kind,omitempty"`
}

// Call is a call the compiler bound: to a declaration of the repo, or to
// something that is not its code (Ext: a package, the language's library).
type Call struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Name string `json:"name"`
	Ext  bool   `json:"ext,omitempty"`
	To   *Decl  `json:"to,omitempty"`
}

type document struct {
	Version   int    `json:"version"`
	Files     int    `json:"files"`
	Truncated bool   `json:"truncated"`
	Calls     []Call `json:"calls"`
}

type key struct {
	path string
	line int
	name string
}

// Index answers what a call binds to.
type Index struct {
	Files     int
	Truncated bool
	calls     map[key]Call
}

// Lookup returns the binding of the call named name at path:line. Two calls
// of that name on one line that bind differently are not answered.
func (ix *Index) Lookup(path string, line int, name string) (Call, bool) {
	if ix == nil {
		return Call{}, false
	}
	c, ok := ix.calls[key{path, line, name}]
	return c, ok
}

// Len is the number of calls bound.
func (ix *Index) Len() int {
	if ix == nil {
		return 0
	}
	return len(ix.calls)
}

// Parse reads the tool's output.
func Parse(b []byte) (*Index, error) {
	var doc document
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("índice de TypeScript ilegible: %w", err)
	}
	if doc.Version != 1 {
		return nil, fmt.Errorf("versión del índice de TypeScript no soportada: %d", doc.Version)
	}
	ix := &Index{Files: doc.Files, Truncated: doc.Truncated, calls: make(map[key]Call, len(doc.Calls))}
	clash := map[key]bool{}
	for _, c := range doc.Calls {
		if c.Path == "" || c.Name == "" || c.Line <= 0 || !c.Ext && c.To == nil {
			continue
		}
		k := key{c.Path, c.Line, c.Name}
		if prev, dup := ix.calls[k]; dup && !same(prev, c) {
			clash[k] = true
			continue
		}
		ix.calls[k] = c
	}
	for k := range clash {
		delete(ix.calls, k)
	}
	return ix, nil
}

func same(a, b Call) bool {
	if a.Ext != b.Ext || (a.To == nil) != (b.To == nil) {
		return false
	}
	return a.To == nil || *a.To == *b.To
}

const (
	// MaxOutput bounds what is read from the tool.
	MaxOutput = 256 << 20
	// Timeout bounds one run.
	Timeout = 3 * time.Minute
	// minNode is the oldest Node the tool runs on.
	minNode = 18
	// permNode is the first Node whose permission model is stable: from it
	// on the tool runs unable to write, to start processes or to read
	// outside the repo and itself.
	permNode = 24
)

// Tool is how the indexer is started.
type Tool struct {
	Node   string // the node binary
	Script string // tools/tsindex/index.mjs, with its node_modules next to it
	Major  int    // node's major version
}

var (
	findOnce sync.Once
	found    Tool
	foundOK  bool
)

// Find returns the tool: TSINDEX_BIN (the script), then tsindex/index.mjs
// next to the running binary, then tools/tsindex up from the working
// directory (development); and node from TSINDEX_NODE or PATH. ok is false
// when there is no script with its compiler, or no usable Node.
func Find() (Tool, bool) {
	findOnce.Do(func() { found, foundOK = find() })
	return found, foundOK
}

func find() (Tool, bool) {
	var cands []string
	if b := os.Getenv("TSINDEX_BIN"); b != "" {
		cands = append(cands, b)
	}
	if exe, err := os.Executable(); err == nil {
		cands = append(cands, filepath.Join(filepath.Dir(exe), "tsindex", "index.mjs"))
	}
	if wd, err := os.Getwd(); err == nil {
		for d := wd; ; d = filepath.Dir(d) {
			cands = append(cands, filepath.Join(d, "tools", "tsindex", "index.mjs"))
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	script := ""
	for _, c := range cands {
		if st, err := os.Stat(c); err != nil || st.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(c), "node_modules", "typescript", "package.json")); err == nil {
			script = c
			break
		}
	}
	if script == "" {
		return Tool{}, false
	}
	node := os.Getenv("TSINDEX_NODE")
	if node == "" {
		p, err := exec.LookPath("node")
		if err != nil {
			return Tool{}, false
		}
		node = p
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--version")
	cmd.Env = env()
	out, err := cmd.Output()
	if err != nil {
		return Tool{}, false
	}
	major, _ := strconv.Atoi(strings.SplitN(strings.TrimPrefix(strings.TrimSpace(string(out)), "v"), ".", 2)[0])
	if major < minNode {
		return Tool{}, false
	}
	abs, err := filepath.Abs(script)
	if err != nil {
		return Tool{}, false
	}
	return Tool{Node: node, Script: abs, Major: major}, true
}

// ErrUnavailable means the tool cannot run here.
var ErrUnavailable = errors.New("el analizador de TypeScript no está disponible (Node y make tsindex)")

// Run indexes dir. The tool runs with a minimal environment (no secrets),
// in its own process group, killed at the timeout, with a capped output
// and, where Node supports it, without permission to write, to start
// processes or to read outside dir and its own files.
func Run(ctx context.Context, t Tool, dir string) (*Index, error) {
	if t.Node == "" || t.Script == "" {
		return nil, ErrUnavailable
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	args := []string{"--max-old-space-size=3072"}
	if t.Major >= permNode {
		tool, err := filepath.EvalSymlinks(filepath.Dir(t.Script))
		if err != nil {
			return nil, err
		}
		args = append(args, "--permission", "--allow-fs-read="+root, "--allow-fs-read="+tool)
	}
	args = append(args, t.Script, root)
	cmd := exec.CommandContext(ctx, t.Node, args...)
	cmd.Dir = os.TempDir()
	cmd.Env = env()
	gitexec.ProcessGroup(cmd)
	cmd.WaitDelay = 5 * time.Second
	out, err := gitexec.Output(cmd, MaxOutput)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("el índice de TypeScript superó el tiempo límite")
		}
		if errors.Is(err, gitexec.ErrOutputTooLarge) {
			return nil, errors.New("el índice de TypeScript supera el tamaño máximo")
		}
		msg := strings.TrimSpace(err.Error())
		if i := strings.IndexByte(msg, '\n'); i > 0 {
			msg = msg[:i]
		}
		return nil, fmt.Errorf("el analizador de TypeScript falló: %s", msg)
	}
	return Parse(out)
}

// env keeps only what Node needs to start.
func env() []string {
	keep := map[string]bool{"PATH": true, "HOME": true, "TMPDIR": true, "LANG": true}
	out := []string{"NODE_OPTIONS=", "NO_COLOR=1"}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if keep[k] {
			out = append(out, kv)
		}
	}
	return out
}
