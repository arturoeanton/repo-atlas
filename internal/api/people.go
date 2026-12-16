package api

import (
	"strconv"

	"github.com/gofiber/fiber/v3"

	"github.com/arturoeanton/repo-atlas/internal/analysis/people"
)

// peopleRepos returns the «Personas» data of the visible repos (results
// stored before the view have none).
func peopleRepos(w *wsCtx) []people.Repo {
	// Normalized once by the loader (cached data is shared: never mutated here).
	return w.Loaded.Result.People.Filter(func(repo string) bool { return w.Allowed[repo] }).Repos
}

// people serves the «Personas» view (see docs/PEOPLE_CONTRACT.md): who knows
// each area, activity, intent comments and PRs. Raw blame is not included:
// lines are resolved one by one with /people/line.
func (s *Server) people(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	repos := peopleRepos(w)
	out := make([]people.Repo, 0, len(repos))
	window := people.Window{}
	for _, r := range repos {
		out = append(out, r.Public())
		if !r.Available {
			continue
		}
		window.Commits += r.Window.Commits
		window.Limit = max(window.Limit, r.Window.Limit)
		window.Shallow = window.Shallow || r.Window.Shallow
		if window.Since == "" || r.Window.Since < window.Since {
			window.Since = r.Window.Since
		}
		if r.Window.Until > window.Until {
			window.Until = r.Window.Until
		}
	}
	return c.JSON(fiber.Map{
		"analyzed":   len(w.Loaded.Result.People.Repos) > 0,
		"fictional":  w.WS.IsDemo,
		"window":     window,
		"repos":      out,
		"max_files":  people.DefaultMaxFiles,
		"github_prs": anyPRs(out),
	})
}

func anyPRs(rs []people.Repo) bool {
	for _, r := range rs {
		if len(r.PRs) > 0 {
			return true
		}
	}
	return false
}

// personLite is what the viewer needs to show a person.
type personLite struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Login     string `json:"login,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
}

type expertOut struct {
	personLite
	Share     float64  `json:"share"`
	LastTouch string   `json:"last_touch,omitempty"`
	Lines     *float64 `json:"lines,omitempty"`
}

func lite(r *people.Repo, id string) *personLite {
	p := r.Person(id)
	if p == nil {
		return nil
	}
	return &personLite{ID: p.ID, Name: p.Name, Login: p.Login, AvatarURL: p.AvatarURL}
}

func experts(r *people.Repo, xs []people.Expert) []expertOut {
	out := []expertOut{}
	for _, e := range xs {
		if p := lite(r, e.ID); p != nil {
			out = append(out, expertOut{personLite: *p, Share: e.Share, LastTouch: e.LastTouch, Lines: e.Lines})
		}
	}
	return out
}

type commitOut struct {
	people.CommitRef
	Person *personLite `json:"person,omitempty"`
}

func commitWithPerson(r *people.Repo, c *people.CommitRef) *commitOut {
	if c == nil {
		return nil
	}
	return &commitOut{CommitRef: *c, Person: lite(r, c.Author)}
}

// fileContext is the people context of a file: who knows it (or its
// area), the declared owners and the last change.
func fileContext(r *people.Repo, path string) fiber.Map {
	out := fiber.Map{"available": r.Available, "window": r.Window, "experts": []expertOut{}, "declared_owners": []string{}}
	if !r.Available {
		out["reason"] = r.Reason
		return out
	}
	if f := r.File(path); f != nil {
		out["experts"] = experts(r, f.Experts)
		out["declared_owners"] = f.DeclaredOwners
		out["last"] = commitWithPerson(r, f.Last)
		out["blamed"] = f.Blamed
		out["pre_window_share"] = f.PreWindow
		out["commits"] = f.Commits
		out["source"] = "file"
	} else if a := r.AreaFor(path); a != nil {
		out["experts"] = experts(r, a.Experts)
		out["declared_owners"] = a.DeclaredOwners
		if len(a.Recent) > 0 {
			out["last"] = commitWithPerson(r, &a.Recent[0])
		}
		out["source"] = "area"
		out["area"] = a.Path
	}
	return out
}

func (s *Server) peopleRepo(c fiber.Ctx) (*people.Repo, string, error) {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return nil, "", err
	}
	repo, path := c.Query("repo"), c.Query("path")
	if !w.Allowed[repo] {
		return nil, "", fail(fiber.StatusNotFound, "el repositorio no está en el análisis")
	}
	if path == "" || len(path) > 1024 || !validRepoPath(path) {
		return nil, "", fail(fiber.StatusBadRequest, "ruta inválida")
	}
	for _, r := range peopleRepos(w) {
		if r.Repo == repo {
			r := r
			return &r, path, nil
		}
	}
	// Analyzed before «Personas» existed.
	return &people.Repo{Repo: repo, Reason: "Este análisis es anterior a la vista Personas: reanaliza el workspace para verla."}, path, nil
}

// peopleFile: GET /people/file?repo=&path= → who knows the file.
func (s *Server) peopleFile(c fiber.Ctx) error {
	r, path, err := s.peopleRepo(c)
	if err != nil {
		return err
	}
	out := fileContext(r, path)
	out["repo"], out["path"] = r.Repo, path
	return c.JSON(out)
}

// peopleLine: GET /people/line?repo=&path=&line= → who brought the line
// (from the stored blame) plus the context of its file.
func (s *Server) peopleLine(c fiber.Ctx) error {
	r, path, err := s.peopleRepo(c)
	if err != nil {
		return err
	}
	line, err := strconv.Atoi(c.Query("line"))
	if err != nil || line < 1 || line > 10_000_000 {
		return fail(fiber.StatusBadRequest, "línea inválida")
	}
	out := fileContext(r, path)
	out["repo"], out["path"], out["line"] = r.Repo, path, line
	lo := r.Line(path, line)
	out["blamed"] = lo.Blamed
	out["pre_window"] = lo.PreWindow
	if lo.Commit != nil {
		out["commit"] = commitWithPerson(r, lo.Commit)
	}
	return c.JSON(out)
}
