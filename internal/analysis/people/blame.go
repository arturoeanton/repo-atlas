package people

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/gitlog"
	"github.com/arturoeanton/repo-atlas/internal/gitexec"
)

// maxBlameBytes caps the porcelain output of one file.
const maxBlameBytes = 48 << 20

// blameLine is the origin of one current line.
type blameLine struct {
	sha       string
	key       string // identity key
	when      time.Time
	subject   string
	preWindow bool
}

var porcelainHead = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64}) (\d+) (\d+)(?: \d+)?$`)

// blameArgs builds the git arguments: ignore whitespace (-w) and follow code
// moved or copied within and across files (-M -C). In a full history the
// root commit counts as a normal commit (--root); in a shallow clone the
// grafted commit is a boundary and its lines predate the analyzed history.
func blameArgs(dir, path string, shallow bool, lo, hi int) []string {
	args := []string{"-C", dir, "-c", "blame.markIgnoredLines=false", "-c", "core.quotepath=off",
		"blame", "--line-porcelain", "--no-textconv", "-w", "-M", "-C"}
	if !shallow {
		args = append(args, "--root")
	}
	if lo > 0 {
		args = append(args, "-L", strconv.Itoa(lo)+","+strconv.Itoa(hi))
	}
	return append(args, "HEAD", "--", path)
}

// blameRaw runs git blame on path (optionally only lines lo..hi) and
// returns the cleaned porcelain output.
func blameRaw(ctx context.Context, dir, path string, shallow bool, lo, hi int) ([]byte, error) {
	if path == "" || strings.HasPrefix(path, "-") || strings.Contains(path, "\x00") {
		return nil, errors.New("ruta inválida")
	}
	out, err := gitexec.Output(gitexec.Command(ctx, "", blameArgs(dir, path, shallow, lo, hi)...), maxBlameBytes)
	if err != nil {
		return nil, err
	}
	return gitlog.Clean(out), nil
}

// parsePorcelain reads `git blame --line-porcelain`. It returns the lines
// in order and the first final line number.
func parsePorcelain(out []byte, ids *identities, pre func(sha string, when time.Time, boundary bool) bool) ([]blameLine, int, error) {
	type info struct {
		name, mail, subject, key string
		when                     time.Time
		boundary                 bool
	}
	cache := map[string]*info{}
	var lines []blameLine
	first := 0
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	var cur *info
	var curSHA string
	for sc.Scan() {
		l := sc.Text()
		if strings.HasPrefix(l, "\t") {
			if cur == nil {
				continue
			}
			if cur.key == "" {
				cur.key = ids.add(cur.name, cur.mail)
			}
			lines = append(lines, blameLine{sha: curSHA, key: cur.key, when: cur.when, subject: cur.subject, preWindow: pre(curSHA, cur.when, cur.boundary)})
			cur = nil
			continue
		}
		if m := porcelainHead.FindStringSubmatch(l); m != nil {
			curSHA = m[1]
			if first == 0 {
				first, _ = strconv.Atoi(m[3])
			}
			if c, ok := cache[curSHA]; ok {
				cur = c
			} else {
				cur = &info{}
				cache[curSHA] = cur
			}
			continue
		}
		if cur == nil {
			continue
		}
		k, v, _ := strings.Cut(l, " ")
		switch k {
		case "author":
			cur.name = v
		case "author-mail":
			cur.mail = strings.TrimSuffix(strings.TrimPrefix(v, "<"), ">")
		case "author-time":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				cur.when = time.Unix(n, 0).In(cur.when.Location())
			}
		case "author-tz":
			if loc := parseTZ(v); loc != nil {
				cur.when = cur.when.In(loc)
			}
		case "summary":
			cur.subject = trimText(v, 160)
		case "boundary":
			cur.boundary = true
		}
	}
	if err := sc.Err(); err != nil {
		return lines, first, err
	}
	return lines, first, nil
}

// parseTZ reads git's "-0300" offsets.
func parseTZ(v string) *time.Location {
	t, err := time.Parse("-0700", v)
	if err != nil {
		return nil
	}
	_, off := t.Zone()
	return time.FixedZone(v, off)
}
