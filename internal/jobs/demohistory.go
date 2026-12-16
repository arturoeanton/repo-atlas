package jobs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/gitexec"
)

// demoAuthor is a fictional contributor of the demo history. The noreply
// address only carries the fictional login (no numeric id, so no avatar is
// ever fetched); emails are never stored or shown.
type demoAuthor struct{ Name, Login string }

var demoPeople = []demoAuthor{
	{"Lucía Fernández", "lfernandez-demo"}, // 0
	{"Martín Ríos", "mrios-demo"},          // 1
	{"Sofía Herrera", "sherrera-demo"},     // 2
	{"Diego Castro", "dcastro-demo"},       // 3
	{"Valentina Paz", "vpaz-demo"},         // 4
	{"Tomás Aguirre", "taguirre-demo"},     // 5
}

// demoTeams: who works on each demo repo (first = main author).
var demoTeams = map[string][]int{
	"api-gateway":       {1, 2, 3},
	"billing-service":   {0, 5, 1},
	"invoices-core":     {2, 0, 4},
	"ml-scoring":        {3, 4},
	"platform-monorepo": {4, 1, 5, 0},
	"web-portal":        {5, 4},
	"shared-contracts":  {1, 2},
}

// DemoHistory copies the demo repo at src into dst and gives it a scripted
// git history (fictional authors, dates relative to the week of now) whose
// last commit has exactly the files of src. The history is deterministic
// for a given week. Nothing is executed but git (fast-import), with the
// locked-down configuration of gitexec.
func DemoHistory(ctx context.Context, src, dst string, now time.Time) (string, error) {
	files, err := copyTree(src, dst)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", errors.New("el repo de demo está vacío")
	}
	home := filepath.Join(filepath.Dir(dst), ".home-demo")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return "", err
	}
	if out, err := gitexec.Output(gitexec.Command(ctx, home, "-C", dst, "init", "-q", "-b", "main", "--template="), 1<<16); err != nil {
		return "", fmt.Errorf("git init: %v %s", err, out)
	}
	stream := demoStream(filepath.Base(src), dst, files, now)
	cmd := gitexec.Command(ctx, home, "-C", dst, "fast-import", "--quiet", "--date-format=raw")
	cmd.Stdin = bytes.NewReader(stream)
	if _, err := gitexec.Output(cmd, 1<<20); err != nil {
		return "", fmt.Errorf("git fast-import: %w", err)
	}
	if _, err := gitexec.Output(gitexec.Command(ctx, home, "-C", dst, "read-tree", "HEAD"), 1<<16); err != nil {
		return "", fmt.Errorf("git read-tree: %w", err)
	}
	return dst, nil
}

// copyTree copies regular files (no symlinks, no .git) and returns their
// slash paths, sorted.
func copyTree(src, dst string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(out, b, 0o644); err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(files)
	return files, err
}

func hashN(s string, n int) int {
	h := sha256.Sum256([]byte(s))
	return int(binary.BigEndian.Uint32(h[:4]) % uint32(n))
}

type demoChange struct {
	path    string
	content []byte
}

type demoCommit struct {
	author  demoAuthor
	when    time.Time
	subject string
	changes []demoChange
}

// demoStream builds the fast-import stream. Each file is written in up to
// three versions (≈45 %, ≈75 % and 100 % of its lines) by people of the
// repo's team, area by area, spread over the last ~44 weeks.
func demoStream(repo, dir string, files []string, now time.Time) []byte {
	team := demoTeams[repo]
	if len(team) == 0 {
		team = []int{hashN(repo, len(demoPeople)), hashN(repo+"/2", len(demoPeople))}
	}
	who := func(i int) demoAuthor { return demoPeople[team[i%len(team)]] }
	areaOf := func(p string) string {
		if i := strings.Index(p, "/"); i > 0 {
			return p[:i]
		}
		return ""
	}
	// Steps: 0 = first version, 1 = extension, 2 = final.
	type step struct {
		area string
		n    int
		pick int
	}
	byStep := map[step][]demoChange{}
	var keys []step
	for _, p := range files {
		b, _ := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p)))
		area := areaOf(p)
		owner := hashN(repo+":"+area, len(team))
		lines := bytes.SplitAfter(b, []byte("\n"))
		versions := [][]byte{b}
		if len(lines) >= 12 {
			cut := func(f float64) []byte { return bytes.Join(lines[:int(float64(len(lines))*f)], nil) }
			versions = [][]byte{cut(0.45), cut(0.75), b}
		}
		for i, v := range versions {
			n := i
			if len(versions) == 1 {
				n = 0
			}
			// The main owner of the area writes the first version; later
			// versions go to teammates in about half of the files.
			pick := owner
			if n > 0 && hashN(p+fmt.Sprint(n), 2) == 1 {
				pick = owner + n
			}
			k := step{area, n, pick % len(team)}
			if _, ok := byStep[k]; !ok {
				keys = append(keys, k)
			}
			byStep[k] = append(byStep[k], demoChange{p, v})
		}
	}
	sort.SliceStable(keys, func(i, j int) bool {
		if keys[i].n != keys[j].n {
			return keys[i].n < keys[j].n
		}
		if keys[i].area != keys[j].area {
			return keys[i].area < keys[j].area
		}
		return keys[i].pick < keys[j].pick
	})
	var commits []demoCommit
	for _, k := range keys {
		ch := byStep[k]
		for len(ch) > 0 {
			m := min(len(ch), 2)
			commits = append(commits, demoCommit{author: who(k.pick), subject: demoSubject(repo, k.area, k.n, ch[:m]), changes: ch[:m]})
			ch = ch[m:]
		}
	}
	// Dates: from ~44 weeks ago to this week, weekdays, office hours (UTC-3).
	start := mondayOf(now).AddDate(0, 0, -7*44)
	span := 44 * 7
	tz := time.FixedZone("-0300", -3*3600)
	for i := range commits {
		d := span * i / max(1, len(commits))
		t := start.AddDate(0, 0, d)
		for t.Weekday() == time.Saturday || t.Weekday() == time.Sunday {
			t = t.AddDate(0, 0, 1)
		}
		h := 9 + hashN(fmt.Sprint(repo, i), 9)
		commits[i].when = time.Date(t.Year(), t.Month(), t.Day(), h, hashN(fmt.Sprint(i, repo), 60), 0, 0, tz)
	}
	var b bytes.Buffer
	for i, c := range commits {
		id := fmt.Sprintf("%s <%s@users.noreply.github.com> %d -0300", c.author.Name, c.author.Login, c.when.Unix())
		fmt.Fprintf(&b, "commit refs/heads/main\nmark :%d\nauthor %s\ncommitter %s\n", i+1, id, id)
		fmt.Fprintf(&b, "data %d\n%s\n", len(c.subject), c.subject)
		if i > 0 {
			fmt.Fprintf(&b, "from :%d\n", i)
		}
		for _, ch := range c.changes {
			fmt.Fprintf(&b, "M 100644 inline %s\ndata %d\n", ch.path, len(ch.content))
			b.Write(ch.content)
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}
	return b.Bytes()
}

func mondayOf(t time.Time) time.Time {
	t = t.UTC()
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
}

// demoSubject writes a plausible commit subject (Spanish, like the demo).
func demoSubject(repo, area string, n int, ch []demoChange) string {
	scope := area
	if scope == "" {
		scope = repo
	}
	base := strings.TrimSuffix(path.Base(ch[0].path), path.Ext(ch[0].path))
	if len(ch) > 1 {
		if len(ch) == 2 {
			base += " y 1 archivo más"
		} else {
			base += fmt.Sprintf(" y %d archivos más", len(ch)-1)
		}
	}
	var opts []string
	switch n {
	case 0:
		opts = []string{"%s: primera versión de %s", "%s: agrega %s", "%s: estructura inicial de %s"}
	case 1:
		opts = []string{"%s: completa %s", "%s: maneja errores en %s", "%s: amplía %s con casos de borde"}
	default:
		opts = []string{"%s: ajustes finales en %s", "%s: revisa %s tras la revisión del equipo", "%s: timeouts y reintentos en %s", "%s: documenta %s"}
	}
	return fmt.Sprintf(opts[hashN(repo+scope+base, len(opts))], scope, base)
}
