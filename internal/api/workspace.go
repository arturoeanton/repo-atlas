package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/arturoeanton/repo-atlas/internal/ai"
	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
	"github.com/arturoeanton/repo-atlas/internal/metrics"
	"github.com/arturoeanton/repo-atlas/internal/store/db"
)

type wsCtx struct {
	WS      db.Workspace
	Loaded  *Loaded // nil when never analyzed
	Allowed map[string]bool
}

func (s *Server) loadWorkspace(c fiber.Ctx) error {
	u := user(c)
	ws, err := s.visibleWorkspace(c.Context(), u, param(c, "ws"))
	if err != nil {
		return err
	}
	// Restricted to the repos the user can see now (visible.go).
	l, allowed, err := s.visibleResult(c.Context(), u, ws)
	if err != nil {
		return err
	}
	c.Locals("ws", &wsCtx{WS: ws, Loaded: l, Allowed: allowed})
	return c.Next()
}

func wsOf(c fiber.Ctx) *wsCtx { return c.Locals("ws").(*wsCtx) }

// needResult fails with 409 while the workspace has no analysis yet.
func needResult(w *wsCtx) error {
	if w.Loaded == nil {
		return fail(fiber.StatusConflict, "el workspace todavía no tiene un análisis terminado")
	}
	return nil
}

func (w *wsCtx) aiWorkspace() *ai.Workspace {
	return &ai.Workspace{Slug: w.WS.Slug, Result: w.Loaded.Result, Delivery: w.Loaded.Data.Delivery, Allowed: w.Allowed}
}

func (s *Server) workspaceInfo(c fiber.Ctx) error {
	w := wsOf(c)
	u := user(c)
	out := fiber.Map{"slug": w.WS.Slug, "name": w.WS.Name, "demo": w.WS.IsDemo,
		// Declaring connections (links.go) is for the owner.
		"can_edit": !w.WS.IsDemo && w.WS.OwnerID.Valid && w.WS.OwnerID.Int64 == u.ID}
	if a, err := s.Store.LatestAnalysis(c.Context(), w.WS.ID); err == nil {
		out["analysis"] = analysisJSON(a, w.WS.Slug)
	}
	if w.Loaded != nil {
		var repos []fiber.Map
		langs := map[string]bool{}
		for _, r := range w.Loaded.Result.Repos {
			repos = append(repos, fiber.Map{"id": r.Repo.ID, "name": r.Repo.Name, "full_name": r.Repo.FullName, "commit_sha": r.CommitSHA, "kind": r.Type.Kind, "monorepo": r.Monorepo != nil, "owners": owners(r)})
			for _, l := range analyzedLangs(r) {
				if l != "Protobuf" {
					langs[displayLang(l)] = true
				}
			}
		}
		out["repos"] = repos
		out["languages"] = keys(langs)
		out["analyzed_at"] = w.Loaded.Data.At
		out["result_id"] = w.Loaded.ResultID
		// Made by an older analyzer: what it learned since is not in it.
		out["stale"] = w.Loaded.Data.Analyzer != pipeline.Version
		// Partial analysis: stage -> notes (already filtered to visible repos).
		if d, ok := w.Loaded.Data.Extra["degraded"]; ok && d != nil {
			out["degraded"] = d
		}
		var sms, fls []fiber.Map
		for _, f := range w.Loaded.Result.Flows {
			fls = append(fls, fiber.Map{"id": f.ID, "critical": f.Critical})
		}
		for _, r := range w.Loaded.Result.Repos {
			for _, sm := range r.StateMachines {
				sms = append(sms, fiber.Map{"id": sm.ID, "name": sm.Name})
			}
		}
		out["flows"], out["machines"] = fls, sms
	}
	return c.JSON(out)
}

func displayLang(l string) string {
	switch l {
	case "C#":
		return ".NET"
	case "TypeScript", "JavaScript":
		return "TypeScript"
	}
	return l
}

func owners(r model.RepoResult) []string {
	seen := map[string]bool{}
	var out []string
	for _, o := range r.Inventory.CodeOwners {
		for _, t := range o.Owners {
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	if out == nil {
		out = []string{}
	}
	return out
}

// dataModel serves the inferred data model restricted to the repos the user
// can see (see docs/DATA_MODEL_CONTRACT.md).
func (s *Server) dataModel(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	return c.JSON(s.mergedDataModel(c.Context(), w))
}

func (s *Server) topology(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	// Results stored before Normalized existed may carry null lists.
	return c.JSON(w.Loaded.Result.Topology.Normalized())
}

// aiNames returns the AI flow and use-case names when the theory is cached.
func (s *Server) aiTheory(ctx context.Context, w *wsCtx) *ai.TheoryAI {
	key := ai.TheoryKey(w.aiWorkspace())
	b, ok := s.Agent.Cache.Get(ctx, key)
	if !ok {
		return nil
	}
	var t ai.TheoryAI
	if json.Unmarshal(b, &t) != nil {
		return nil
	}
	return &t
}

func flowNames(t *ai.TheoryAI) map[string]string {
	m := map[string]string{}
	if t != nil {
		for _, n := range t.FlowNames {
			m[n.ID] = n.Name
		}
	}
	return m
}

func (s *Server) flowList(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	names := flowNames(s.aiTheory(c.Context(), w))
	out := []fiber.Map{}
	for _, f := range w.Loaded.Result.Flows {
		out = append(out, fiber.Map{"id": f.ID, "name": orStr(names[f.ID], f.Name), "detected_name": f.DetectedName, "ai_named": names[f.ID] != "", "trigger": f.Trigger, "kind": f.Kind, "repos": f.Repos, "steps": flows.Body(f.Steps), "critical": f.Critical, "confidence": f.Confidence,
			"method": f.Method, "route": f.Route, "repo": f.Repo, "framework": f.Framework, "handler": f.Handler, "group": f.Group, "file": f.File, "cross_repo": f.CrossRepo, "internal": f.Internal})
	}
	return c.JSON(out)
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (s *Server) flowDetail(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	names := flowNames(s.aiTheory(c.Context(), w))
	for _, f := range w.Loaded.Result.Flows {
		if f.ID == param(c, "id") {
			f.Name = orStr(names[f.ID], f.Name)
			f = ai.ApplyURLs(f, ai.LoadURLAI(c.Context(), s.Agent.Cache, &ai.Workspace{Result: w.Loaded.Result}), outboundsByRepo(w))
			return c.JSON(fiber.Map{"flow": f, "findings": stepFindings(w, f), "queries": stepQueries(w, f), "ai_named": names[f.ID] != ""})
		}
	}
	return fail(fiber.StatusNotFound, "el flujo no existe")
}

// stepFindings maps step numbers to the findings of the functions it runs.
func stepFindings(w *wsCtx, f flows.Flow) map[int][]model.Finding {
	byFunc := map[string][]model.Finding{}
	for _, r := range w.Loaded.Result.Repos {
		for _, x := range r.Findings {
			if x.FuncID != "" {
				byFunc[x.FuncID] = append(byFunc[x.FuncID], x)
			}
		}
	}
	out := map[int][]model.Finding{}
	for _, st := range f.Steps {
		out[st.N] = append(out[st.N], byFunc[st.Handler]...)
		for _, r := range w.Loaded.Result.Repos {
			for _, x := range r.Findings {
				if x.Evidence.Repo == st.Evidence.Repo && x.Evidence.Path == st.Evidence.Path && x.Evidence.Line == st.Evidence.Line && !hasFinding(out[st.N], x.ID) {
					out[st.N] = append(out[st.N], x)
				}
			}
		}
	}
	return out
}

func hasFinding(xs []model.Finding, id string) bool {
	for _, x := range xs {
		if x.ID == id {
			return true
		}
	}
	return false
}

func (s *Server) machineList(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	out := []fiber.Map{}
	for _, x := range s.machinesOf(c.Context(), w) {
		sm := x.M
		out = append(out, fiber.Map{"id": sm.ID, "name": sm.Name, "entity": sm.Entity, "repo": x.Repo, "states": len(sm.States), "transitions": len(sm.Transitions), "alerts": len(sm.Alerts), "source": sm.Source, "ai": sm.AI != nil})
	}
	// Richest lifecycles first: a soft delete («* → deleted») is a machine,
	// but not the one to open first.
	sort.SliceStable(out, func(i, j int) bool { return out[i]["transitions"].(int) > out[j]["transitions"].(int) })
	return c.JSON(out)
}

func (s *Server) machineDetail(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	for _, x := range s.machinesOf(c.Context(), w) {
		if x.M.ID == param(c, "id") {
			return c.JSON(fiber.Map{"machine": x.M, "repo": x.Repo, "lang": x.Lang})
		}
	}
	return fail(fiber.StatusNotFound, "la máquina de estados no existe")
}

func langOf(r model.RepoResult) string {
	if len(r.Inventory.Languages) > 0 {
		return r.Inventory.Languages[0].Name
	}
	return ""
}

func (s *Server) useCases(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	t := s.aiTheory(c.Context(), w)
	texts := map[string]ai.UseCaseText{}
	if t != nil {
		for _, u := range t.UseCases {
			texts[u.ID] = u
		}
	}
	names := flowNames(t)
	out := []fiber.Map{}
	for _, u := range w.Loaded.Result.UseCases {
		m := fiber.Map{"use_case": u, "name": u.Name, "actor": "", "summary": "", "ai": false}
		if x, ok := texts[u.ID]; ok {
			m["name"], m["actor"], m["summary"], m["ai"] = orStr(x.Name, u.Name), x.Actor, x.Summary, true
		} else if n := names[u.FlowID]; n != "" {
			m["name"], m["ai"] = n, true
		}
		out = append(out, m)
	}
	return c.JSON(out)
}

func (s *Server) theory(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	aw := w.aiWorkspace()
	base := w.Loaded.Result.Theory
	t := s.aiTheory(c.Context(), w)
	var crit *flows.Flow
	for i := range w.Loaded.Result.Flows {
		if w.Loaded.Result.Flows[i].Critical {
			crit = &w.Loaded.Result.Flows[i]
		}
	}
	critName := ""
	if crit != nil {
		critName = orStr(flowNames(t)[crit.ID], crit.Trigger)
	}
	return c.JSON(fiber.Map{"base": base, "rule_sentence": ai.RuleSentence(aw, base), "ai": t, "critical_flow_name": critName, "repos": len(w.Loaded.Result.Repos)})
}

func (s *Server) theoryAI(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Context(), theoryTimeout)
	defer cancel()
	// Shared with a concurrent request or the post-analysis pre-generation
	// of the same result and visibility: one provider call, not two.
	aw := w.aiWorkspace()
	t, err := s.bg.shared(ctx, aiKey("theory", w.Loaded.ResultID, w.Allowed), theoryTimeout, func(ctx context.Context) (any, error) {
		return ai.GenerateTheory(ctx, s.AI, s.Agent.Cache, aw, w.Loaded.Result.Theory)
	})
	if err != nil {
		return aiFailure("no se pudo generar la teoría", err)
	}
	return c.JSON(t)
}

const theoryTimeout = 5 * time.Minute

// aiKey identifies an AI generation over a result as seen by a visibility
// set (singleflight key).
func aiKey(kind string, resultID int64, allowed map[string]bool) string {
	names := make([]string, 0, len(allowed))
	for n, ok := range allowed {
		if ok {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return fmt.Sprintf("%s|%d|%s", kind, resultID, strings.Join(names, "\x00"))
}

func allRepos(l *Loaded) map[string]bool {
	m := map[string]bool{}
	for _, rv := range l.Data.Repos {
		m[rv.Name] = true
	}
	return m
}

// AfterAnalysis schedules the AI pre-generation of a finished analysis on
// the bounded background pool and returns at once (jobs.Deps.OnDone). One
// per result; cancelled by Close.
func (s *Server) AfterAnalysis(ctx context.Context, workspaceID int64) {
	var id int64
	if err := s.Store.Pool.QueryRow(ctx, `SELECT id FROM workspace_results WHERE workspace_id = $1 ORDER BY id DESC LIMIT 1`, workspaceID).Scan(&id); err != nil {
		return
	}
	s.bg.goKey(fmt.Sprintf("pregen|%d", id), func(ctx context.Context) { s.PregenerateTheory(ctx, workspaceID) })
}

// PregenerateTheory runs after an analysis so the theory is ready
// (best-effort, synchronous: seed-demo waits for it; the worker goes
// through AfterAnalysis).
func (s *Server) PregenerateTheory(ctx context.Context, workspaceID int64) {
	l, err := s.Loader.Latest(ctx, workspaceID)
	if err != nil || l == nil {
		return
	}
	// «Resumen» first (the landing tab): queued, generated one repo at a time.
	s.pregenerateSummaries(ctx, l)
	if _, err := s.bg.shared(ctx, aiKey("theory", l.ResultID, allRepos(l)), theoryTimeout, func(ctx context.Context) (any, error) {
		return ai.GenerateTheory(ctx, s.AI, s.Agent.Cache, &ai.Workspace{Slug: "", Result: l.Result}, l.Result.Theory)
	}); err != nil {
		slog.Info("teoría por IA no generada", "err", err)
	}
	if ctx.Err() != nil {
		return // shutting down
	}
	// Then the AI completion of the data model when coverage asks for it
	// (sequential: one provider call at a time).
	s.pregenerateDataModel(ctx, l)
	if ctx.Err() != nil {
		return
	}
	s.pregenerateStates(ctx, l)
	if ctx.Err() != nil {
		return
	}
	s.pregenerateURLs(ctx, l)
}

func (s *Server) metrics(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	days := 90
	switch c.Query("period") {
	case "30":
		days = 30
	case "365":
		days = 365
	}
	var filter map[string]bool
	if rs := c.Query("repos"); rs != "" {
		filter = map[string]bool{}
		parts := strings.Split(rs, ",")
		if len(parts) > maxListParam {
			return fail(fiber.StatusBadRequest, "demasiados repos en el filtro")
		}
		for _, r := range parts {
			filter[strings.TrimSpace(r)] = true
		}
	}
	teams := map[string][]string{}
	for _, r := range w.Loaded.Result.Repos {
		for _, t := range owners(r) {
			teams[t] = append(teams[t], r.Repo.Name)
		}
	}
	if team := c.Query("team"); team != "" {
		f := map[string]bool{}
		for _, r := range teams[team] {
			if filter == nil || filter[r] {
				f[r] = true
			}
		}
		filter = f
	}
	code := w.Loaded.Result.Code
	if filter != nil {
		var rows []metrics.RepoHealth
		for _, r := range code.Repos {
			if filter[r.Repo] {
				rows = append(rows, r)
			}
		}
		code.Repos = orEmptyRows(rows)
		code.GitAvailable = false
		for _, r := range w.Loaded.Result.Repos {
			if filter[r.Repo.Name] && r.Git.Available {
				code.GitAvailable = true
			}
		}
	}
	// Coverage handed to the workspace wins over what the analysis found.
	uploads, err := s.Store.CoverageReports(c.Context(), w.WS.ID)
	if err != nil {
		return err
	}
	over := map[string]metrics.CoverageOverride{}
	for repo, u := range uploads {
		if w.Allowed[repo] {
			over[repo] = metrics.CoverageOverride{Pct: u.Pct, Source: model.CoverageFromUpload + " · " + u.At.Format("2006-01-02")}
		}
	}
	code.Repos = metrics.ApplyCoverage(code.Repos, code.Thresholds, over)
	// Hotspots over the chosen period, in the chosen repos.
	code.Hotspots, code.HotspotDays = metrics.HotspotsFor(w.Loaded.Result.Repos, days, filter)
	raw := metrics.DeliveryRaw{}
	if w.Loaded.Data.Delivery != nil {
		raw = *w.Loaded.Data.Delivery
	}
	now := time.Now()
	if !raw.FetchedAt.IsZero() {
		now = raw.FetchedAt
	}
	delivery := metrics.ComputeDelivery(raw, now, days, filter)
	teamList := keys(map[string]bool{})
	for t := range teams {
		teamList = append(teamList, t)
	}
	sort.Strings(teamList)
	var repoNames []string
	for _, r := range w.Loaded.Result.Repos {
		repoNames = append(repoNames, r.Repo.Name)
	}
	errs := map[string]string{}
	for r, e := range raw.Errors {
		if filter == nil || filter[r] {
			errs[r] = e
		}
	}
	u := user(c)
	return c.JSON(fiber.Map{"code": code, "delivery": delivery, "teams": teamList, "repos": repoNames, "delivery_errors": errs,
		"sources":    metrics.BuildSources(w.Loaded.Result.Repos, code.Repos, raw, filter),
		"can_upload": !w.WS.IsDemo && w.WS.OwnerID.Valid && w.WS.OwnerID.Int64 == u.ID})
}

func orEmptyRows(x []metrics.RepoHealth) []metrics.RepoHealth {
	if x == nil {
		return []metrics.RepoHealth{}
	}
	return x
}

func (s *Server) troubleshoot(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	var body struct {
		Symptom string `json:"symptom"`
	}
	if err := c.Bind().Body(&body); err != nil || strings.TrimSpace(body.Symptom) == "" {
		return fail(fiber.StatusBadRequest, "describe el síntoma")
	}
	body.Symptom = truncRunes(body.Symptom, maxQuestionLen)
	ctx, cancel := context.WithTimeout(c.Context(), 4*time.Minute)
	defer cancel()
	d := ai.Troubleshoot(ctx, s.AI, s.Agent.Cache, w.aiWorkspace(), strings.TrimSpace(body.Symptom), flowNames(s.aiTheory(ctx, w)))
	return c.JSON(d)
}

// agent streams the answer as Server-Sent Events.
func (s *Server) agent(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	var req ai.AgentRequest
	if err := c.Bind().Body(&req); err != nil || strings.TrimSpace(req.Message) == "" {
		return fail(fiber.StatusBadRequest, "escribe una pregunta")
	}
	if len([]rune(req.Message)) > maxQuestionLen {
		return fail(fiber.StatusRequestEntityTooLarge, fmt.Sprintf("la pregunta es demasiado larga (máximo %d caracteres)", maxQuestionLen))
	}
	if len(req.Mentions) > 4*ai.MaxMentions {
		return fail(fiber.StatusBadRequest, "demasiadas referencias con @")
	}
	if len(req.History) > 20 {
		req.History = req.History[len(req.History)-20:]
	}
	// Only plain user/assistant text is accepted as history.
	var hist []ai.Message
	for _, m := range req.History {
		if (m.Role == "user" || m.Role == "assistant") && m.Content != "" {
			hist = append(hist, ai.Message{Role: m.Role, Content: truncRunes(m.Content, maxHistoryMsg)})
		}
	}
	req.History = hist
	aw := w.aiWorkspace()
	uid := user(c).ID
	if !s.lim().openStream(uid) {
		return fail(fiber.StatusTooManyRequests, "ya tienes respuestas del agente en curso: espera a que terminen")
	}
	c.Set("Content-Type", "text/event-stream")
	c.Set("Cache-Control", "no-cache")
	c.Set("Connection", "keep-alive")
	c.Set("X-Accel-Buffering", "no")
	return c.SendStreamWriter(func(bw *bufio.Writer) {
		defer s.lim().closeStream(uid)
		ctx, cancel := context.WithTimeout(context.Background(), agentStreamTimeout)
		defer cancel()
		emit := func(e ai.Event) {
			b, _ := json.Marshal(e)
			if _, err := fmt.Fprintf(bw, "event: %s\ndata: %s\n\n", e.Type, b); err != nil {
				cancel()
				return
			}
			if err := bw.Flush(); err != nil {
				cancel() // client went away
			}
		}
		s.Agent.Run(ctx, aw, req, emit)
	})
}

// agentStreamTimeout bounds an agent SSE stream (also ends it when the
// client goes away: the next write fails and cancels the context).
const agentStreamTimeout = 10 * time.Minute

// aiFailure logs the provider error and answers 503 without echoing it
// (it may carry hosts, paths or provider responses).
func aiFailure(msg string, err error) error {
	if errors.Is(err, ai.ErrDisabled) {
		return fail(fiber.StatusServiceUnavailable, msg+": no hay un proveedor de IA disponible")
	}
	slog.Warn(msg, "err", err)
	return fail(fiber.StatusServiceUnavailable, msg+": el proveedor de IA no respondió correctamente")
}

// mentions suggests what «@» can reference in the chat: repos, files,
// endpoints, tables, infrastructure and state machines of the repos the user
// can see.
func (s *Server) mentions(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	q := c.Query("q")
	if len([]rune(q)) > 120 {
		q = string([]rune(q)[:120])
	}
	ms := ai.SearchMentions(w.aiWorkspace(), q, 20)
	if ms == nil {
		ms = []ai.Mention{}
	}
	return c.JSON(fiber.Map{"items": ms})
}
