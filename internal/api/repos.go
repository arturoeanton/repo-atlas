package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/github"
	"github.com/arturoeanton/repo-atlas/internal/jobs"
	"github.com/arturoeanton/repo-atlas/internal/redact"
	"github.com/arturoeanton/repo-atlas/internal/store/db"
)

// RepoRow is a row of the repos table.
type RepoRow struct {
	ID           int64      `json:"id"`
	FullName     string     `json:"full_name"`
	Owner        string     `json:"owner"`
	Name         string     `json:"name"`
	Description  string     `json:"description"`
	Private      bool       `json:"private"`
	Languages    []string   `json:"languages"`
	Runtime      string     `json:"runtime,omitempty"`
	Kind         string     `json:"kind,omitempty"`
	KindLabel    string     `json:"kind_label,omitempty"`
	AnalyzedAt   *time.Time `json:"analyzed_at"`
	Health       *int       `json:"health"`
	CriticalHits int        `json:"critical_findings"`
	Demo         bool       `json:"demo"`
	PushedAt     *time.Time `json:"pushed_at"`
	Workspace    string     `json:"workspace,omitempty"`
}

// ReposResponse includes the indicators shown above the table.
type ReposResponse struct {
	Repos     []RepoRow  `json:"repos"`
	Total     int        `json:"total"`
	Orgs      []string   `json:"orgs"`
	Analyzed  int        `json:"analyzed"`
	Monorepos int        `json:"monorepos"`
	MonoTools []string   `json:"monorepo_tools"`
	Languages []string   `json:"languages"`
	Critical  int        `json:"critical_findings"`
	CritRepos int        `json:"critical_repos"`
	SyncedAt  *time.Time `json:"synced_at"`
}

var kindLabels = map[string]string{model.KindMonorepo: "Monorepo", model.KindService: "Servicio", model.KindFrontend: "Frontend", model.KindLibrary: "Librería", model.KindApplication: "Aplicación"}

func (s *Server) listRepos(c fiber.Ctx) error {
	u := user(c)
	repos, err := s.Store.ListUserRepos(c.Context(), u.ID)
	if err != nil {
		return err
	}
	// Latest analysis per repo.
	type latest struct {
		at   time.Time
		data model.RepoResult
	}
	results := map[int64]latest{}
	// Only the repos this user can see (never every tenant's results).
	// The newest result per repo through repo_results_latest_idx (was a sort
	// of every stored result), and only the fields this table reads: facts,
	// files, entries and git stats can be tens of MB per repo.
	// list_data is a stored generated column (migration 00003): reading data
	// itself would decompress every full result.
	rows, err := s.Store.Pool.Query(c.Context(), `SELECT r.id, rr.created_at, rr.list_data
		FROM repos r
		CROSS JOIN LATERAL (SELECT x.created_at, x.list_data FROM repo_results x WHERE x.repo_id = r.id ORDER BY x.created_at DESC LIMIT 1) rr
		WHERE r.is_demo OR EXISTS (SELECT 1 FROM user_repos ur WHERE ur.repo_id = r.id AND ur.user_id = $1)`, u.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var at time.Time
		var b []byte
		if err := rows.Scan(&id, &at, &b); err != nil {
			rows.Close()
			return err
		}
		var r model.RepoResult
		if json.Unmarshal(b, &r) == nil {
			results[id] = latest{at, r}
		}
	}
	rows.Close()
	wsOf := map[int64]string{}
	wrows, err := s.Store.Pool.Query(c.Context(), `SELECT wr.repo_id, w.slug FROM workspace_repos wr JOIN workspaces w ON w.id = wr.workspace_id WHERE w.is_demo OR w.owner_id = $1
		ORDER BY (SELECT count(*) FROM workspace_repos x WHERE x.workspace_id = w.id) = 1 DESC, w.id DESC`, u.ID)
	if err == nil {
		for wrows.Next() {
			var id int64
			var slug string
			if wrows.Scan(&id, &slug) == nil {
				if _, ok := wsOf[id]; !ok {
					wsOf[id] = slug
				}
			}
		}
		wrows.Close()
	}

	org, lang, vis, typ, q := c.Query("org"), strings.ToLower(c.Query("lang")), c.Query("visibility"), c.Query("type"), strings.ToLower(c.Query("q"))
	resp := ReposResponse{Repos: []RepoRow{}, Orgs: []string{}, Languages: []string{}, MonoTools: []string{}}
	orgs, langs, tools := map[string]bool{}, map[string]bool{}, map[string]bool{}
	critRepos := 0
	for _, r := range repos {
		row := RepoRow{ID: r.ID, FullName: r.FullName, Owner: r.Owner, Name: r.Name, Description: r.Description, Private: r.Private, Demo: r.IsDemo, Workspace: wsOf[r.ID], Languages: []string{}}
		if r.PushedAt.Valid {
			t := r.PushedAt.Time
			row.PushedAt = &t
		}
		_ = json.Unmarshal(r.Languages, &row.Languages)
		if l, ok := results[r.ID]; ok {
			t := l.at
			row.AnalyzedAt = &t
			h := l.data.Code.Health
			row.Health = &h
			row.Kind = l.data.Type.Kind
			row.KindLabel = kindLabels[row.Kind]
			if l.data.Monorepo != nil {
				row.KindLabel = fmt.Sprintf("Monorepo · %d paquetes", len(l.data.Monorepo.Packages))
				for _, t := range l.data.Monorepo.Tools {
					tools[t] = true
				}
			}
			row.Languages = analyzedLangs(l.data)
			row.Runtime = l.data.Inventory.Runtime
			for _, f := range l.data.Findings {
				if f.Severity == model.SevHigh {
					row.CriticalHits++
				}
			}
			for _, sm := range l.data.StateMachines {
				for _, a := range sm.Alerts {
					if a.Severity == model.SevHigh {
						row.CriticalHits++
					}
				}
			}
			resp.Analyzed++
			if row.Kind == model.KindMonorepo {
				resp.Monorepos++
			}
			if row.CriticalHits > 0 {
				critRepos++
				resp.Critical += row.CriticalHits
			}
		}
		orgs[r.Owner] = true
		for _, l := range row.Languages {
			langs[l] = true
		}
		if org != "" && r.Owner != org {
			continue
		}
		if vis == "private" && !r.Private || vis == "public" && r.Private {
			continue
		}
		if typ != "" && row.Kind != typ {
			continue
		}
		if lang != "" && !containsFold(row.Languages, lang) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(r.FullName+" "+r.Description), q) {
			continue
		}
		resp.Repos = append(resp.Repos, row)
	}
	resp.Total = len(repos)
	resp.CritRepos = critRepos
	resp.Orgs = keys(orgs)
	resp.Languages = keys(langs)
	resp.MonoTools = keys(tools)
	if u.UpdatedAt.Valid && len(u.TokenEnc) > 0 {
		t := u.UpdatedAt.Time
		resp.SyncedAt = &t
	}
	return c.JSON(resp)
}

func analyzedLangs(r model.RepoResult) []string {
	var out []string
	for _, l := range r.Inventory.Languages {
		if l.Name == "SQL" || l.Name == "Shell" || (l.Pct < 5 && len(out) > 0) {
			continue
		}
		out = append(out, l.Name)
		if len(out) == 3 {
			break
		}
	}
	if out == nil {
		out = []string{}
	}
	return out
}

func containsFold(xs []string, s string) bool {
	for _, x := range xs {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *Server) syncRepos(c fiber.Ctx) error {
	u := user(c)
	if len(u.TokenEnc) == 0 {
		return fail(fiber.StatusBadRequest, "esta sesión no tiene token de GitHub: entra con GitHub o con un token para sincronizar")
	}
	token, err := s.openToken(u)
	if err != nil {
		return fail(fiber.StatusUnauthorized, err.Error())
	}
	n, err := s.sync(c.Context(), u, token)
	if err != nil {
		if errors.Is(err, github.ErrUnauthorized) {
			return fail(fiber.StatusUnauthorized, err.Error())
		}
		slog.Warn("sincronización con GitHub falló", "user", u.Login, "err", err)
		return fail(fiber.StatusBadGateway, "GitHub no respondió: intenta de nuevo en unos minutos")
	}
	_, _ = s.Store.Pool.Exec(c.Context(), `UPDATE users SET updated_at = now() WHERE id = $1`, u.ID)
	return c.JSON(fiber.Map{"synced": n})
}

// sync stores the repos the token can see and grants them to the user.
func (s *Server) sync(ctx context.Context, u db.User, token string) (int, error) {
	client, err := github.New(token)
	if err != nil {
		return 0, err
	}
	repos, err := client.ListRepos(ctx)
	if err != nil {
		return 0, err
	}
	ids := make([]int64, 0, len(repos))
	for _, r := range repos {
		langs, _ := json.Marshal(nonEmpty(r.Language))
		row, err := s.Store.UpsertRepo(ctx, db.UpsertRepoParams{
			GithubID: pgtype.Int8{Int64: r.ID, Valid: true}, Owner: r.Owner, Name: r.Name, FullName: r.FullName, Private: r.Private,
			DefaultBranch: r.DefaultBranch, Description: r.Description, Languages: langs, SizeKb: int32(r.SizeKB),
			PushedAt: pgtype.Timestamptz{Time: r.PushedAt, Valid: !r.PushedAt.IsZero()}, HtmlUrl: r.HTMLURL, CloneUrl: r.CloneURL,
		})
		if err != nil {
			return 0, err
		}
		if err := s.Store.GrantRepo(ctx, db.GrantRepoParams{UserID: u.ID, RepoID: row.ID}); err != nil {
			return 0, err
		}
		ids = append(ids, row.ID)
	}
	// Access lost on GitHub is lost here too (results and files included).
	// Only with the complete list: a capped listing would revoke valid grants.
	if len(repos) < github.MaxRepos {
		if err := s.Store.RevokeReposExcept(ctx, u.ID, ids); err != nil {
			return 0, err
		}
	}
	return len(repos), nil
}

func nonEmpty(s string) []string {
	if s == "" {
		return []string{}
	}
	return []string{s}
}

func (s *Server) createAnalysis(c fiber.Ctx) error {
	u := user(c)
	var body struct {
		RepoIDs   []int64 `json:"repo_ids"`
		Workspace string  `json:"workspace"`
	}
	if err := c.Bind().Body(&body); err != nil {
		return fail(fiber.StatusBadRequest, "cuerpo inválido")
	}
	ctx := c.Context()
	var ws db.Workspace
	var err error
	var prepare func(q *db.Queries) error
	if body.Workspace != "" && !validSlug(body.Workspace) {
		return fail(fiber.StatusNotFound, "el workspace no existe")
	}
	body.RepoIDs = uniqueIDs(body.RepoIDs)
	if body.Workspace != "" && len(body.RepoIDs) == 0 {
		// Re-analyze an existing workspace.
		ws, err = s.visibleWorkspace(ctx, u, body.Workspace)
		if err != nil {
			return err
		}
	} else {
		if len(body.RepoIDs) == 0 {
			return fail(fiber.StatusBadRequest, "elige al menos un repositorio")
		}
		if len(body.RepoIDs) > 50 {
			return fail(fiber.StatusBadRequest, "como máximo 50 repositorios por análisis")
		}
		repos, err := s.Store.GetReposByIDs(ctx, body.RepoIDs)
		if err != nil {
			return err
		}
		if len(repos) != len(body.RepoIDs) {
			return fail(fiber.StatusNotFound, "algún repositorio no existe")
		}
		allDemo, owners := true, map[string]bool{}
		for _, r := range repos {
			// Same answer as a missing id: never reveal another user's repo.
			ok, err := s.Store.CanSeeRepo(ctx, db.CanSeeRepoParams{UserID: u.ID, ID: r.ID})
			if err != nil || !ok {
				return fail(fiber.StatusNotFound, "algún repositorio no existe")
			}
			allDemo = allDemo && r.IsDemo
			owners[r.Owner] = true
		}
		// The shared demo workspace holds the demo organization's repos and
		// nothing else: other demo-visible repos (local fixtures) analyzed
		// together get a workspace of their own, like any selection.
		if allDemo && len(owners) == 1 && owners["acme"] {
			ws, err = s.Store.UpsertWorkspace(ctx, db.UpsertWorkspaceParams{Slug: "acme", Name: "acme", IsDemo: true})
			// The upsert returns whatever row holds the slug: if a user owns an
			// "acme" workspace, demo repos must not be pushed into it.
			if err == nil && !ws.IsDemo {
				return fail(fiber.StatusConflict, "el workspace de demo no está disponible")
			}
		} else {
			// One repo → its own workspace "owner/repo" (slug owner-repo), so
			// "Analizar" opens that repo and not the owner's first one. Several
			// repos of one owner → "owner"; mixed owners → the user's login.
			slug, name := u.Login, u.Login
			switch {
			case len(repos) == 1:
				slug, name = repos[0].Owner+"-"+repos[0].Name, repos[0].Owner+"/"+repos[0].Name
			case len(owners) == 1:
				slug = keys(owners)[0]
				name = slug
			}
			ws, err = s.ownWorkspace(ctx, u, slug, name)
		}
		if err != nil {
			return err
		}
		// The selection defines the workspace: re-analyzing with another
		// selection replaces its repos (single-repo workspaces stay single).
		// Applied in StartAnalysis' transaction, and only when no analysis
		// of the workspace is running (it would read a moving set).
		prepare = func(q *db.Queries) error {
			if !ws.IsDemo {
				if err := q.ClearWorkspaceRepos(ctx, ws.ID); err != nil {
					return err
				}
			}
			for _, r := range repos {
				if err := q.AddWorkspaceRepo(ctx, db.AddWorkspaceRepoParams{WorkspaceID: ws.ID, RepoID: r.ID}); err != nil {
					return err
				}
			}
			return nil
		}
	}
	s.reapStale(ctx)
	stages, _ := json.Marshal(jobs.InitialStages())
	// One active analysis per workspace: a second request (double click, two
	// tabs, two users of the demo) gets the running one, with 200.
	a, existing, err := s.Store.StartAnalysis(ctx, ws.ID, pgtype.Int8{Int64: u.ID, Valid: !u.IsDemo}, stages, prepare, s.enqueueTx)
	if err != nil {
		return err
	}
	if existing {
		return c.JSON(fiber.Map{"id": a.ID, "workspace": ws.Slug, "existing": true})
	}
	s.runInline(a.ID)
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"id": a.ID, "workspace": ws.Slug})
}

// ownWorkspace finds or creates a workspace owned by the user with a slug
// that is unique across users.
func (s *Server) ownWorkspace(ctx context.Context, u db.User, slug, name string) (db.Workspace, error) {
	slug = slugify(slug)
	for i := 0; i < 20; i++ {
		cand := slug
		if i == 1 {
			cand = slug + "-" + slugify(u.Login)
		} else if i > 1 {
			cand = fmt.Sprintf("%s-%d", slug, i)
		}
		ws, err := s.Store.GetWorkspaceBySlug(ctx, cand)
		if err != nil {
			ws, err = s.Store.UpsertWorkspace(ctx, db.UpsertWorkspaceParams{Slug: cand, Name: name, OwnerID: pgtype.Int8{Int64: u.ID, Valid: true}})
			if err != nil {
				return ws, err
			}
			// A concurrent request may have taken the slug between the lookup
			// and the upsert (ON CONFLICT returns that row): never adopt it.
		}
		if ws.OwnerID.Valid && ws.OwnerID.Int64 == u.ID && !ws.IsDemo {
			return ws, nil
		}
	}
	return db.Workspace{}, fail(fiber.StatusConflict, "no se pudo crear el workspace")
}

func uniqueIDs(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := ids[:0:0]
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func slugify(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			b.WriteRune(r)
		} else if r == '_' || r == '.' || r == ' ' {
			b.WriteRune('-')
		}
	}
	if b.Len() == 0 {
		return "workspace"
	}
	if b.Len() > 60 {
		return b.String()[:60]
	}
	return b.String()
}

// visibleWorkspace returns a workspace the user owns, or the demo one. Any
// other slug (someone else's, malformed or missing) is the same 404.
func (s *Server) visibleWorkspace(ctx context.Context, u db.User, slug string) (db.Workspace, error) {
	if !validSlug(slug) {
		return db.Workspace{}, fail(fiber.StatusNotFound, "el workspace no existe")
	}
	ws, err := s.Store.GetWorkspaceBySlug(ctx, slug)
	if err != nil {
		return ws, fail(fiber.StatusNotFound, "el workspace no existe")
	}
	if !ws.IsDemo && (!ws.OwnerID.Valid || ws.OwnerID.Int64 != u.ID) {
		return ws, fail(fiber.StatusNotFound, "el workspace no existe")
	}
	return ws, nil
}

func (s *Server) getAnalysis(c fiber.Ctx) error {
	id, err := strconv.ParseInt(param(c, "id"), 10, 64)
	if err != nil {
		return fail(fiber.StatusBadRequest, "id inválido")
	}
	// A worker that died leaves its analysis "running": close it with a
	// clear message so the UI stops polling (throttled).
	s.reapStale(c.Context())
	a, err := s.Store.GetAnalysis(c.Context(), id)
	if err != nil {
		return err
	}
	ws, err := s.Store.Pool.Query(c.Context(), `SELECT slug, is_demo, owner_id FROM workspaces WHERE id = $1`, a.WorkspaceID)
	if err != nil {
		return err
	}
	var slug string
	var demo bool
	var owner pgtype.Int8
	for ws.Next() {
		_ = ws.Scan(&slug, &demo, &owner)
	}
	ws.Close()
	if !demo && (!owner.Valid || owner.Int64 != user(c).ID) {
		return fail(fiber.StatusNotFound, "no encontrado")
	}
	return c.JSON(analysisJSON(a, slug))
}

func analysisJSON(a db.Analysis, slug string) fiber.Map {
	var stages []jobs.StageState
	_ = json.Unmarshal(a.Stages, &stages)
	m := fiber.Map{"id": a.ID, "workspace": slug, "status": a.Status, "stages": stages, "error": a.Error, "created_at": a.CreatedAt.Time}
	if a.FinishedAt.Valid {
		m["finished_at"] = a.FinishedAt.Time
	}
	return m
}

func (s *Server) listWorkspaces(c fiber.Ctx) error {
	u := user(c)
	s.reapStale(c.Context())
	// One query (was 1 + 2 per workspace): latest analysis and repo count.
	rows, err := s.Store.Pool.Query(c.Context(), `SELECT w.slug, w.name, w.is_demo,
		(SELECT count(*) FROM workspace_repos wr WHERE wr.workspace_id = w.id),
		a.id, a.workspace_id, a.created_by, a.status, a.stages, a.error, a.created_at, a.started_at, a.finished_at
		FROM workspaces w
		LEFT JOIN LATERAL (SELECT * FROM analyses x WHERE x.workspace_id = w.id ORDER BY x.id DESC LIMIT 1) a ON true
		WHERE w.is_demo OR w.owner_id = $1
		ORDER BY w.is_demo DESC, w.created_at DESC`, u.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []fiber.Map{}
	for rows.Next() {
		var slug, name string
		var demo bool
		var n int64
		var aid, awid pgtype.Int8
		var status, aerr pgtype.Text
		var a db.Analysis
		if err := rows.Scan(&slug, &name, &demo, &n, &aid, &awid, &a.CreatedBy, &status, &a.Stages, &aerr, &a.CreatedAt, &a.StartedAt, &a.FinishedAt); err != nil {
			return err
		}
		m := fiber.Map{"slug": slug, "name": name, "demo": demo, "repos": n}
		if aid.Valid {
			a.ID, a.WorkspaceID, a.Status, a.Error = aid.Int64, awid.Int64, status.String, aerr.String
			m["analysis"] = analysisJSON(a, slug)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return c.JSON(out)
}

func (s *Server) repoPackages(c fiber.Ctx) error {
	u := user(c)
	// The repo name is accepted too (/r/platform-monorepo/packages).
	id, err := s.visibleRepo(c.Context(), u, param(c, "id"))
	if err != nil {
		return err
	}
	rr, err := s.Store.LatestRepoResult(c.Context(), id)
	if err != nil {
		return fail(fiber.StatusNotFound, "el repositorio no tiene análisis")
	}
	var r model.RepoResult
	if err := json.Unmarshal(rr.Data, &r); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"repo": r.Repo, "commit_sha": r.CommitSHA, "analyzed_at": rr.CreatedAt.Time, "kind": r.Type.Kind, "monorepo": r.Monorepo, "inventory": r.Inventory})
}

// visibleRepo resolves a repo id, name or full name among the repos the user
// can see (demo or granted). Resolving the name globally first would pick
// another tenant's repo with the same name and hide the user's own.
func (s *Server) visibleRepo(ctx context.Context, u db.User, ref string) (int64, error) {
	notFound := fail(fiber.StatusNotFound, "el repositorio no existe")
	if ref == "" || len(ref) > maxRepoParam {
		return 0, notFound
	}
	var id int64
	if n, err := strconv.ParseInt(ref, 10, 64); err == nil {
		id = n
	} else if err := s.Store.Pool.QueryRow(ctx, `SELECT r.id FROM repos r
		WHERE (r.name = $1 OR r.full_name = $1)
		  AND (r.is_demo OR EXISTS (SELECT 1 FROM user_repos ur WHERE ur.repo_id = r.id AND ur.user_id = $2))
		ORDER BY (r.full_name = $1) DESC, r.is_demo DESC, r.id LIMIT 1`, ref, u.ID).Scan(&id); err != nil {
		return 0, notFound
	}
	if ok, err := s.Store.CanSeeRepo(ctx, db.CanSeeRepoParams{UserID: u.ID, ID: id}); err != nil || !ok {
		return 0, notFound
	}
	return id, nil
}

// getFile serves lines of an analyzed file. Content only comes from
// repo_files (what the analysis stored) of a repo the user can see; the path
// is never used to touch the filesystem.
func (s *Server) getFile(c fiber.Ctx) error {
	u := user(c)
	repo := c.Query("repo")
	path := c.Query("path")
	if !validRepoPath(path) {
		return fail(fiber.StatusNotFound, "el archivo no está en el análisis")
	}
	id, err := s.visibleRepo(c.Context(), u, repo)
	if err != nil {
		return err
	}
	sha := c.Query("sha")
	if len(sha) > 64 {
		return fail(fiber.StatusBadRequest, "commit inválido")
	}
	if sha == "" {
		rr, err := s.Store.LatestRepoResult(c.Context(), id)
		if err != nil {
			return fail(fiber.StatusNotFound, "el repositorio no tiene análisis")
		}
		sha = rr.CommitSha
	}
	content, err := s.Store.GetRepoFile(c.Context(), db.GetRepoFileParams{RepoID: id, CommitSha: sha, Path: path})
	if err != nil {
		return fail(fiber.StatusNotFound, "el archivo no está en el análisis")
	}
	lines := strings.Split(content, "\n")
	start, _ := strconv.Atoi(c.Query("start"))
	end, _ := strconv.Atoi(c.Query("end"))
	if start < 1 {
		start = 1
	}
	if end < start || end > len(lines) {
		end = len(lines)
	}
	if start > len(lines) {
		start = len(lines)
	}
	if end-start+1 > maxFileLines {
		end = start + maxFileLines - 1
	}
	// Secret-shaped values (keys, tokens, password = "…") are masked by
	// default: a citation opened while sharing the screen or a recorded demo
	// must not show them. The file is the user's own repo, so ?reveal=1 (the
	// «Mostrar» button) returns it as stored. See docs/DECISIONS.md.
	out := lines[start-1 : end]
	masked := 0
	if c.Query("reveal") != "1" {
		// Whole file: a key body is masked even when the range starts inside it.
		all, _ := redact.Lines(lines)
		for i := start - 1; i < end; i++ {
			if all[i] != lines[i] {
				masked++
			}
		}
		out = all[start-1 : end]
	}
	return c.JSON(fiber.Map{"repo": repo, "path": path, "commit_sha": sha, "start": start, "end": end, "total": len(lines), "lines": out, "masked": masked})
}
