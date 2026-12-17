// Package csindex runs repoatlas-csindex (tools/csindex, Roslyn) on a C#
// repository and answers what the receiver of each call really is: a type of
// the repo, of the .NET runtime, or of a package the analysis does not have.
// The tool only parses and binds source files (no MSBuild, no NuGet restore,
// no analyzers): nothing from the repo is executed. When the tool or the
// .NET runtime is missing, the analysis goes on without it.
package csindex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/gitexec"
)

// Kinds of a receiver type.
const (
	KindRepo      = "repo"      // declared in the repo's own source
	KindFramework = "framework" // from the .NET runtime / ASP.NET Core
	KindExternal  = "external"  // from a package: RecvFull has its namespace when the package was referenced
)

// Call is what Roslyn knows about one member call «x.Method(…)».
type Call struct {
	Path      string   `json:"path"`
	Line      int      `json:"line"`
	Name      string   `json:"name"`
	Recv      string   `json:"recv,omitempty"`
	RecvFull  string   `json:"recv_full,omitempty"`
	RecvKind  string   `json:"recv_kind,omitempty"`
	RecvBases []string `json:"recv_bases,omitempty"`
	// Root is the head of a chain: «_context» in «_context.Users.Where(…).ToListAsync()».
	Root      string   `json:"root,omitempty"`
	RootKind  string   `json:"root_kind,omitempty"`
	RootBases []string `json:"root_bases,omitempty"`
	Owner     string   `json:"owner,omitempty"` // type declaring the invoked method, when bound
	Ext       bool     `json:"ext,omitempty"`   // extension method (Dapper, LINQ…)
	In        string   `json:"in,omitempty"`    // type containing the call
	// Usings are the file's imported namespaces that are neither the repo's
	// nor System.*: where an external type can come from.
	Usings []string `json:"usings,omitempty"`
	// Elem is the repo entity a query is over («Order» in
	// «_context.Orders.Where(…).ToListAsync()»), and ElemVia the type that
	// says so (DbSet, IQueryable…).
	Elem    string `json:"elem,omitempty"`
	ElemVia string `json:"elem_via,omitempty"`
	// Arg0 is the type of the first argument when the repo declares it:
	// the message of «mediator.Send(command)».
	Arg0 string `json:"arg0,omitempty"`
}

// Type is a type declared in the repo.
type Type struct {
	Name  string   `json:"name"`
	Full  string   `json:"full"`
	Kind  string   `json:"kind"`
	Path  string   `json:"path"`
	Line  int      `json:"line"`
	Bases []string `json:"bases"`
	// Generic are the type's generic bases and interfaces with their
	// arguments: «IRequestHandler<CancelOrderCommand,Boolean>».
	Generic []string `json:"generic,omitempty"`
}

type document struct {
	Version int    `json:"version"`
	Files   int    `json:"files"`
	Types   []Type `json:"types"`
	Calls   []Call `json:"calls"`
}

type key struct {
	path string
	line int
	name string
}

// Index answers lookups by call site.
type Index struct {
	Files int
	Types []Type
	calls map[key]Call
}

// Lookup returns the call «name» at path:line.
func (ix *Index) Lookup(path string, line int, name string) (Call, bool) {
	if ix == nil {
		return Call{}, false
	}
	c, ok := ix.calls[key{path, line, name}]
	return c, ok
}

// Calls returns every indexed call (for aggregation).
func (ix *Index) Calls() []Call {
	if ix == nil {
		return nil
	}
	out := make([]Call, 0, len(ix.calls))
	for _, c := range ix.calls {
		out = append(out, c)
	}
	return out
}

// Parse reads the tool's JSON document.
func Parse(b []byte) (*Index, error) {
	var d document
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("índice de C# ilegible: %w", err)
	}
	if d.Version != 1 {
		return nil, fmt.Errorf("versión de índice de C# desconocida: %d", d.Version)
	}
	ix := &Index{Files: d.Files, Types: d.Types, calls: make(map[key]Call, len(d.Calls))}
	for _, c := range d.Calls {
		k := key{c.Path, c.Line, c.Name}
		if _, dup := ix.calls[k]; !dup { // two calls of one method on a line: keep the first
			ix.calls[k] = c
		}
	}
	return ix, nil
}

// Limits of one run.
const (
	MaxOutput = 256 << 20
	Timeout   = 5 * time.Minute
)

// Find returns the tool to run: CSINDEX_BIN, then repoatlas-csindex next to
// the running binary (csindex/ subdirectory or the same directory), then on
// PATH, then ./bin/csindex (development). "" when there is none.
func Find() string {
	if b := os.Getenv("CSINDEX_BIN"); b != "" {
		return b
	}
	var cands []string
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		cands = append(cands, filepath.Join(dir, "csindex", "repoatlas-csindex"), filepath.Join(dir, "repoatlas-csindex"))
	}
	if p, err := exec.LookPath("repoatlas-csindex"); err == nil {
		cands = append(cands, p)
	}
	if wd, err := os.Getwd(); err == nil {
		for d := wd; ; d = filepath.Dir(d) {
			cands = append(cands, filepath.Join(d, "bin", "csindex", "repoatlas-csindex"))
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return c
		}
	}
	return ""
}

// ErrUnavailable means the tool is not installed.
var ErrUnavailable = errors.New("repoatlas-csindex no está disponible (make csindex)")

// Run indexes dir with bin. The tool runs with a minimal environment (no
// secrets), in its own process group, killed at the timeout, with a capped
// output.
//
// refs are assemblies to bind against besides the runtime (the public SDK
// packages of the repo): they are read as metadata, never loaded.
func Run(ctx context.Context, bin, dir string, refs ...string) (*Index, error) {
	if bin == "" {
		return nil, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	args := []string{dir}
	if len(refs) > 0 {
		f, err := os.CreateTemp("", "csindex-refs-*.txt")
		if err != nil {
			return nil, err
		}
		defer os.Remove(f.Name()) //nolint:errcheck // a temporary list
		_, err = f.WriteString(strings.Join(refs, "\n") + "\n")
		if cerr := f.Close(); err != nil || cerr != nil {
			return nil, errors.Join(err, cerr)
		}
		args = append(args, "--refs", f.Name())
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = os.TempDir()
	cmd.Env = env()
	gitexec.ProcessGroup(cmd)
	cmd.WaitDelay = 5 * time.Second
	out, err := gitexec.Output(cmd, MaxOutput)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("el índice de C# superó el tiempo límite")
		}
		if errors.Is(err, gitexec.ErrOutputTooLarge) {
			return nil, errors.New("el índice de C# supera el tamaño máximo")
		}
		msg := strings.TrimSpace(err.Error())
		if i := strings.IndexByte(msg, '\n'); i > 0 {
			msg = msg[:i]
		}
		return nil, fmt.Errorf("repoatlas-csindex falló: %s", msg)
	}
	return Parse(out)
}

// env keeps only what the .NET runtime needs to start.
func env() []string {
	keep := map[string]bool{"PATH": true, "HOME": true, "TMPDIR": true, "DOTNET_ROOT": true, "LANG": true}
	out := []string{"DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1", "DOTNET_gcServer=0"}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if keep[k] {
			out = append(out, kv)
		}
	}
	return out
}
