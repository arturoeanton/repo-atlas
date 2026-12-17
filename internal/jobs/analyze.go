// Package jobs defines the river jobs and the analysis execution.
package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"

	"github.com/arturoeanton/repo-atlas/internal/analysis/codemetrics"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/people"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
	"github.com/arturoeanton/repo-atlas/internal/app"
	"github.com/arturoeanton/repo-atlas/internal/github"
	"github.com/arturoeanton/repo-atlas/internal/metrics"
	"github.com/arturoeanton/repo-atlas/internal/redact"
	"github.com/arturoeanton/repo-atlas/internal/store"
	"github.com/arturoeanton/repo-atlas/internal/store/db"
)

// AnalyzeArgs is the river job that analyzes a workspace.
type AnalyzeArgs struct {
	AnalysisID int64 `json:"analysis_id"`
}

// Kind implements river.JobArgs.
func (AnalyzeArgs) Kind() string { return "analyze_workspace" }

// MaxAttempts: a network failure (clone, GitHub, database) or a worker shut
// down mid-analysis is retried; deterministic failures (invalid URL, repo too
// large, timeout, no repos) are not (see Retryable and AnalyzeWorker.Work).
const MaxAttempts = 3

// InsertOpts: retried for transient failures only, and unique by analysis
// id (a duplicated insert of the same analysis is a no-op).
func (AnalyzeArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: MaxAttempts, UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

// StageState is the progress of one stage shown in the UI.
type StageState struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Status string `json:"status"` // pending | running | done | failed
	Pct    int    `json:"pct"`
	Detail string `json:"detail,omitempty"`
}

// The stages after the pipeline: what is read from the GitHub API, and
// storing the result.
const (
	StageGitHub = "github"
	StageSave   = "save"
)

// InitialStages is stored when an analysis is created.
func InitialStages() []StageState {
	var out []StageState
	for _, s := range pipeline.Stages {
		out = append(out, StageState{Key: s.Key, Label: s.Label, Status: "pending"})
	}
	return append(out, StageState{Key: StageGitHub, Label: "Datos de GitHub", Status: "pending"},
		StageState{Key: StageSave, Label: "Guardado", Status: "pending"})
}

// Deps are what the analysis needs.
type Deps struct {
	Cfg    app.Config
	Store  *store.Store
	Sealer *store.Sealer
	// OnDone runs after a successful analysis (e.g. pre-generate the theory).
	OnDone func(ctx context.Context, workspaceID int64)
}

// AnalyzeWorker runs AnalyzeArgs jobs.
type AnalyzeWorker struct {
	river.WorkerDefaults[AnalyzeArgs]
	Deps *Deps
}

// Timeout bounds a whole workspace analysis (Execute enforces the same
// bound itself; this one is a few minutes later so the analysis can store
// its own "timeout" failure first).
func (w *AnalyzeWorker) Timeout(*river.Job[AnalyzeArgs]) time.Duration {
	return MaxAnalysisTime + 5*time.Minute
}

// NextRetry spaces the retries of a transient failure (30 s, 60 s, …).
func (w *AnalyzeWorker) NextRetry(job *river.Job[AnalyzeArgs]) time.Time {
	return time.Now().Add(time.Duration(job.Attempt) * 30 * time.Second)
}

// Work implements river.Worker. A deterministic failure cancels the job (no
// retry); a transient one is returned so river retries it, unless it was the
// last attempt. A job whose analysis is no longer active does nothing.
func (w *AnalyzeWorker) Work(ctx context.Context, job *river.Job[AnalyzeArgs]) error {
	err := ExecuteAttempt(ctx, w.Deps, job.Args.AnalysisID, job.Attempt >= job.MaxAttempts)
	switch {
	case err == nil, errors.Is(err, ErrNotActive):
		return nil
	case Retryable(err) && job.Attempt < job.MaxAttempts:
		return err
	default:
		return river.JobCancel(err)
	}
}

type progress struct {
	mu     sync.Mutex
	deps   *Deps
	id     int64
	stages []StageState
	last   time.Time
	token  string // redacted from any stored error
	lost   func() // the row is no longer active: stop the analysis
}

func (p *progress) set(key string, pct int, detail string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	seen, started := false, false
	for i := range p.stages {
		s := &p.stages[i]
		if s.Key == key {
			seen = true
			started = s.Status != "running"
			s.Pct, s.Detail = pct, detail
			s.Status = "running"
			if pct >= 100 {
				s.Status, s.Detail = "done", ""
			}
		} else if !seen && s.Status != "done" && s.Status != "failed" {
			// Earlier stages are complete once a later one starts.
			s.Status, s.Pct, s.Detail = "done", 100, ""
		}
	}
	// A stage that starts is always told: what comes next may take long.
	if pct >= 100 || started || time.Since(p.last) > 500*time.Millisecond {
		p.flush("running", "")
	}
}

func (p *progress) flush(status, errMsg string) {
	// Nothing secret reaches analyses.error or analyses.stages: neither the
	// user's token nor a secret-shaped value from a repo or from git.
	errMsg = p.clean(errMsg)
	for i := range p.stages {
		p.stages[i].Detail = p.clean(p.stages[i].Detail)
	}
	b, _ := json.Marshal(p.stages)
	p.last = time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ok, err := p.deps.Store.UpdateActiveAnalysis(ctx, p.id, status, b, errMsg)
	if err != nil {
		slog.Error("no se pudo guardar el progreso", "analysis", p.id, "err", err)
	} else if !ok && p.lost != nil {
		p.lost()
	}
}

// fail stores the failure: as failed, or (retry) back to queued with the
// reason and fresh stages, so the next attempt starts clean and the
// workspace keeps its one active analysis.
func (p *progress) fail(err error, retry bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	msg := p.clean(err.Error())
	if retry {
		p.stages = InitialStages()
		p.flush("queued", "reintentando: "+msg)
	} else {
		for i := range p.stages {
			if p.stages[i].Status == "running" || p.stages[i].Status == "pending" {
				p.stages[i].Status = "failed"
				break
			}
		}
		p.flush("failed", msg)
	}
	// river stores the returned error in river_job.errors: same redaction.
	return &analysisError{msg: msg, retry: retry}
}

// clean removes the token (raw and as git's Basic header) and secret-shaped
// values from text that is stored or logged.
func (p *progress) clean(s string) string {
	if s == "" {
		return s
	}
	return redact.Block(github.Redact(s, p.token))
}

// MaxAnalysisTime bounds a whole workspace analysis, also when it runs
// inline in the API process (ANALYSIS_INLINE), where nothing else does.
const MaxAnalysisTime = 2 * time.Hour

// Liveness: a running analysis refreshes heartbeat_at every HeartbeatEvery;
// one silent for StaleAfter is failed by ReapStale (crashed worker or API).
// A queued one older than QueuedStaleAfter never found a worker.
const (
	HeartbeatEvery   = 30 * time.Second
	StaleAfter       = 3 * time.Minute
	QueuedStaleAfter = 3 * MaxAnalysisTime
)

// ReapStale fails the analyses whose process died (see store.FailStaleAnalyses).
func ReapStale(ctx context.Context, st *store.Store) {
	if n, err := st.FailStaleAnalyses(ctx, StaleAfter, QueuedStaleAfter); err != nil {
		slog.Warn("no se pudieron cerrar los análisis colgados", "err", err)
	} else if n > 0 {
		slog.Warn("análisis colgados marcados como fallidos", "n", n)
	}
}

// ErrNotActive means the analysis was already finished, failed or reaped:
// a duplicated or retried job has nothing to do.
var ErrNotActive = errors.New("el análisis ya no está activo")

// errLost cancels a running analysis whose row stopped being active
// (reaped as stale while it was slow, or cancelled).
var errLost = errors.New("el análisis fue cancelado o dado por caído")

// analysisError is what Execute returns: the message is already redacted
// (river stores it in river_job.errors) and Retry tells the worker whether
// another attempt could succeed (network, database) or not (invalid URL,
// too large, timeout, no repos).
type analysisError struct {
	msg   string
	retry bool
	lost  bool // closed by someone else while running
}

func (e *analysisError) Error() string { return e.msg }

// Retryable reports whether a failed analysis may succeed on another attempt.
func Retryable(err error) bool {
	var ae *analysisError
	return errors.As(err, &ae) && ae.retry
}

// Lost reports whether the analysis was closed by someone else (reaped,
// cancelled, replaced) while it ran.
func Lost(err error) bool {
	var ae *analysisError
	return errors.As(err, &ae) && ae.lost
}

type transientError struct{ error }

func (e transientError) Unwrap() error { return e.error }

func transient(err error) error { return transientError{err} }

var networkRe = regexp.MustCompile(`(?i)could not resolve host|connection (reset|refused|timed out)|timed out|early eof|rpc failed|unexpected disconnect|returned error: 5\d\d|tls|temporary failure|network is unreachable|remote end hung up`)

// transientClone: git failed for a network reason (not a missing repo, bad
// credentials or a size limit).
func transientClone(err error) bool {
	return !errors.Is(err, github.ErrTooLarge) && networkRe.MatchString(err.Error())
}

// transientDB: the database was unreachable or the statement was cut, not
// a constraint or data error.
func transientDB(err error) bool {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		// 08: connection exception; 57P: operator intervention (shutdown);
		// 40001/40P01: serialization failure, deadlock.
		return strings.HasPrefix(pe.Code, "08") || strings.HasPrefix(pe.Code, "57P") || pe.Code == "40001" || pe.Code == "40P01"
	}
	return pgconn.SafeToRetry(err) || pgconn.Timeout(err)
}

// Execute runs an analysis end to end, as the final attempt: any failure is
// stored as failed. ANALYSIS_INLINE uses it; the worker goes through
// ExecuteAttempt so network failures are retried.
func Execute(ctx context.Context, d *Deps, analysisID int64) error {
	return ExecuteAttempt(ctx, d, analysisID, true)
}

// ExecuteAttempt runs an analysis end to end and stores its results. Nothing
// from the analyzed repos is executed: they are cloned shallowly into a
// temporary directory, read, and deleted. Worker and ANALYSIS_INLINE share
// this path, so both get the same protections.
//
// The analysis must be active (queued or running); otherwise ErrNotActive.
// While it runs a heartbeat keeps it alive; if its row stops being active
// (reaped, cancelled) the run is cancelled. When it fails and lastAttempt is
// false and the cause is transient, it goes back to queued with the reason
// (the worker retries); otherwise it is stored as failed with a clear message.
func ExecuteAttempt(ctx context.Context, d *Deps, analysisID int64, lastAttempt bool) (err error) {
	parent := ctx
	ctx, cancelTimeout := context.WithTimeout(ctx, MaxAnalysisTime)
	defer cancelTimeout()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	a, err := d.Store.GetAnalysis(ctx, analysisID)
	if err != nil {
		return &analysisError{msg: fmt.Sprintf("análisis %d: %v", analysisID, err), retry: transientDB(err)}
	}
	ok, err := d.Store.ClaimAnalysis(ctx, analysisID)
	if err != nil {
		return &analysisError{msg: fmt.Sprintf("análisis %d: %v", analysisID, err), retry: transientDB(err)}
	}
	if !ok {
		return ErrNotActive
	}
	p := &progress{deps: d, id: analysisID, stages: InitialStages(), lost: func() { cancel(errLost) }}
	hbDone := make(chan struct{})
	go func() {
		defer close(hbDone)
		heartbeat(ctx, d.Store, analysisID, func() { cancel(errLost) })
	}()
	defer func() { cancel(nil); <-hbDone }()
	// A panic must neither kill the API (inline mode runs in a bare
	// goroutine) nor leave the analysis "running" forever. The deferred
	// RemoveAll in analyze still runs.
	defer func() {
		if r := recover(); r != nil {
			slog.Error("pánico en el análisis", "analysis", analysisID, "panic", r)
			err = p.fail(errors.New("error interno del análisis"), false)
		}
	}()
	p.flush("running", "")
	ws, err := analyze(ctx, d, a, p)
	if err != nil {
		switch {
		case errors.Is(context.Cause(ctx), errLost):
			// Someone else closed the row: leave it as it is.
			return &analysisError{msg: p.clean(errLost.Error()), lost: true}
		case errors.Is(ctx.Err(), context.DeadlineExceeded) && parent.Err() == nil:
			err = fmt.Errorf("el análisis superó el tiempo máximo de %s y se canceló", humanDur(MaxAnalysisTime))
		case parent.Err() != nil:
			// Shutdown of the worker or API: another attempt can resume it.
			err = transient(fmt.Errorf("el proceso que ejecutaba el análisis se detuvo"))
		}
		var te transientError
		return p.fail(err, !lastAttempt && errors.As(err, &te))
	}
	p.mu.Lock()
	for i := range p.stages {
		p.stages[i].Status, p.stages[i].Pct, p.stages[i].Detail = "done", 100, ""
		if notes := ws.Degraded[p.stages[i].Key]; len(notes) > 0 {
			p.stages[i].Detail = "parcial: " + clipDetail(strings.Join(notes, "; "))
		}
	}
	p.flush("done", "")
	p.mu.Unlock()
	if d.OnDone != nil {
		// OnDone must not block (the API schedules its work on a bounded,
		// cancellable background pool); it outlives this analysis' context.
		d.OnDone(context.WithoutCancel(parent), a.WorkspaceID)
	}
	return nil
}

func humanDur(d time.Duration) string {
	if d%time.Hour == 0 {
		return fmt.Sprintf("%d h", d/time.Hour)
	}
	return fmt.Sprintf("%d min", d/time.Minute)
}

// heartbeat refreshes heartbeat_at until ctx ends; lost is called when the
// row is no longer running (reaped as stale, cancelled).
func heartbeat(ctx context.Context, st *store.Store, id int64, lost func()) {
	t := time.NewTicker(HeartbeatEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			ok, err := st.HeartbeatAnalysis(hctx, id)
			cancel()
			if err == nil && !ok {
				lost()
				return
			}
		}
	}
}

// analyze clones (or copies) the repos, runs the pipeline and saves the
// result. Errors wrapped with transient may succeed on another attempt.
func analyze(ctx context.Context, d *Deps, a db.Analysis, p *progress) (*pipeline.WorkspaceResult, error) {
	repos, err := d.Store.ListWorkspaceRepos(ctx, a.WorkspaceID)
	if err != nil {
		return nil, transient(err)
	}
	if len(repos) == 0 {
		return nil, errors.New("el workspace no tiene repositorios")
	}
	token := ""
	if a.CreatedBy.Valid {
		if u, err := d.Store.GetUser(ctx, a.CreatedBy.Int64); err == nil && len(u.TokenEnc) > 0 {
			if token, err = d.Sealer.Open(store.TokenSubject(u.GithubID.Int64), u.TokenEnc); err != nil {
				return nil, err
			}
		}
	}
	p.token = token
	tmp, err := JobDir(d.Cfg.TmpDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	var inputs []pipeline.RepoInput
	var ghRepos []metrics.RepoID
	byName := map[string]db.Repo{}
	for i, r := range repos {
		p.set("clone", i*100/len(repos), r.FullName)
		byName[r.Name] = r
		ref := model.RepoRef{ID: r.ID, Name: r.Name, FullName: r.FullName}
		if r.IsDemo {
			dir := r.LocalPath
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(d.Cfg.DemoReposDir, dir)
			}
			if _, err := os.Stat(dir); err != nil {
				return nil, fmt.Errorf("no encuentro el repo de demo %s en %s", r.Name, dir)
			}
			// The demo repos have no history of their own: build a scripted
			// one in a copy so «Personas» (and churn) have something to show.
			if hd, err := DemoHistory(ctx, dir, filepath.Join(tmp, fmt.Sprintf("demo-%d-%s", r.ID, r.Name)), time.Now()); err == nil {
				dir = hd
			} else {
				slog.Warn("sin historial sintético para el demo", "repo", r.Name, "err", err)
			}
			inputs = append(inputs, pipeline.RepoInput{Ref: ref, Dir: dir})
			continue
		}
		if r.SizeKb > 0 && int(r.SizeKb)/1024 > d.Cfg.MaxRepoMB {
			return nil, fmt.Errorf("%s pesa %d MB y supera el límite de %d MB (ANALYSIS_MAX_REPO_MB)", r.FullName, r.SizeKb/1024, d.Cfg.MaxRepoMB)
		}
		dir := filepath.Join(tmp, fmt.Sprintf("%d-%s", r.ID, r.Name))
		cctx, cancel := context.WithTimeout(ctx, d.Cfg.RepoTimeout)
		err := github.Clone(cctx, github.CloneOptions{
			URL: r.CloneUrl, Token: token, Branch: r.DefaultBranch, Depth: d.Cfg.CloneDepth,
			MaxBytes: int64(d.Cfg.MaxCloneMB) << 20, MaxFiles: d.Cfg.MaxFiles, Home: filepath.Join(tmp, ".home"),
		}, dir)
		cloneTimedOut := cctx.Err() != nil
		cancel()
		if errors.Is(err, github.ErrTooLarge) {
			err = fmt.Errorf("supera %d MB o %d archivos al clonar (ANALYSIS_MAX_CLONE_MB, ANALYSIS_MAX_FILES)", d.Cfg.MaxCloneMB, d.Cfg.MaxFiles)
		}
		if err != nil {
			err = fmt.Errorf("%s: %w", r.FullName, err)
			if transientClone(err) && ctx.Err() == nil && !cloneTimedOut {
				err = transient(err)
			}
			return nil, err
		}
		inputs = append(inputs, pipeline.RepoInput{Ref: ref, Dir: dir})
		ghRepos = append(ghRepos, metrics.RepoID{Owner: r.Owner, Name: r.Name})
	}
	p.set("clone", 100, "")

	ws, err := pipeline.Run(ctx, inputs, pipeline.Options{Now: time.Now(), MaxCommits: d.Cfg.CloneDepth, PeopleTime: d.Cfg.PeopleTime}, p.set)
	if err != nil {
		return nil, err
	}
	for i := range ws.Repos {
		if ws.Repos[i].CommitSHA == "" {
			// Demo repos are not git checkouts: version them by content.
			ws.Repos[i].CommitSHA = contentSHA(ws.Sources[ws.Repos[i].Repo.Name])
		}
	}

	// Delivery metrics and coverage from the GitHub API (real repos only).
	var delivery *metrics.DeliveryRaw
	if token != "" && len(ghRepos) > 0 {
		// Its own stage, with a time budget: the API is read for as long as
		// that and what is missing is said, instead of an analysis that
		// looks finished and keeps asking GitHub for minutes.
		p.set(StageGitHub, 0, "entregas y pull requests")
		client, err := github.New(token)
		if err == nil {
			re, rerr := regexp.Compile(d.Cfg.DeployWorkflowRe)
			if rerr != nil {
				re = nil
			}
			raw := metrics.FetchDelivery(ctx, client, ghRepos, metrics.FetchOptions{Since: time.Now().AddDate(-2, 0, 0), MaxPRs: d.Cfg.MaxPRs, DeployWorkflow: re, IncidentLabel: d.Cfg.IncidentLabel, Budget: d.Cfg.GitHubTime,
				Progress: func(done, total int) {
					p.set(StageGitHub, done*70/max(total, 1), fmt.Sprintf("entregas y pull requests · %d de %d repos", done, total))
				}})
			delivery = &raw
			late := 0
			for _, msg := range raw.Errors {
				if strings.HasPrefix(msg, "se agotó el tiempo") {
					late++
				}
			}
			if late > 0 {
				ws.Degrade(StageGitHub, fmt.Sprintf("se agotó el tiempo para consultar GitHub (%s; se amplía con ANALYSIS_GITHUB_TIME): %d de %d repos con métricas de entrega parciales", humanDur(max(d.Cfg.GitHubTime, time.Minute)), late, len(ghRepos)))
			}
			p.set(StageGitHub, 70, "cobertura publicada")
			// The report CI published is newer than one committed to the repo.
			cov := metrics.FetchCoverageAll(ctx, client, ghRepos, d.Cfg.GitHubTime/2)
			for i := range ws.Repos {
				r := &ws.Repos[i]
				if dbr := byName[r.Repo.Name]; !dbr.IsDemo {
					if v, ok := cov[dbr.Name]; ok {
						r.Code.Coverage, r.Code.CoverageSource = &v, model.CoverageFromArtifact
					}
					r.Code.Health, r.Code.HealthDetail = codemetrics.Health(r.Code, r.Git, allFindings(*r))
				}
			}
			ws.Code = metrics.BuildCodeHealth(ws.Repos)
			// «Personas»: GitHub logins and merged PRs of the top files
			// (read-only calls, capped; a rate limit just stops them).
			p.set(StageGitHub, 90, "personas")
			targets := map[string]people.GitHubRepo{}
			for _, gr := range ghRepos {
				targets[gr.Name] = people.GitHubRepo{Owner: gr.Owner, Name: gr.Name}
			}
			pctx, pcancel := context.WithTimeout(ctx, max(d.Cfg.GitHubTime/3, time.Minute))
			people.EnrichGitHub(pctx, people.NewGitHubAPI(client.Client), &ws.People, targets, people.MaxGitHubCalls)
			pcancel()
		}
	}
	p.set(StageGitHub, 100, "")
	p.set(StageSave, 0, "guardando el resultado")
	if err := Save(ctx, d.Store, a.WorkspaceID, a.ID, ws, delivery); err != nil {
		if transientDB(err) {
			err = transient(err)
		}
		return nil, err
	}
	// Retention: old results of this workspace and the sources of commits
	// nobody references any more (best-effort: a failure keeps them).
	if keep := d.Cfg.KeepResults; keep > 0 {
		ids := make([]int64, 0, len(repos))
		for _, r := range repos {
			ids = append(ids, r.ID)
		}
		if st, err := d.Store.PruneResults(ctx, a.WorkspaceID, ids, keep); err != nil {
			slog.Warn("no se pudieron podar los resultados viejos", "workspace", a.WorkspaceID, "err", err)
		} else if st.WorkspaceResults+st.RepoResults+st.RepoFiles > 0 {
			slog.Info("resultados viejos podados", "workspace", a.WorkspaceID, "workspace_results", st.WorkspaceResults, "repo_results", st.RepoResults, "repo_files", st.RepoFiles)
		}
	}
	return ws, nil
}

func clipDetail(s string) string {
	if r := []rune(s); len(r) > 300 {
		return string(r[:300]) + "…"
	}
	return s
}

// tmpRootName is the dedicated directory, under ANALYSIS_TMP_DIR, that holds
// the per-job directories (and nothing else: stale ones are swept).
const tmpRootName = "repoatlas-jobs"

// JobDir creates a private (0700) per-job directory under the dedicated
// root, which is itself 0700 and must be a real directory (not a symlink
// planted in a shared /tmp).
func JobDir(base string) (string, error) {
	root := filepath.Join(base, tmpRootName)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	fi, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s no es un directorio", root)
	}
	if fi.Mode().Perm() != 0o700 {
		if err := os.Chmod(root, 0o700); err != nil {
			return "", err
		}
	}
	return os.MkdirTemp(root, "job-*")
}

// CleanStaleJobDirs removes per-job directories older than maxAge, left
// behind by a worker or API that crashed (deferred cleanup never ran). It
// is called at startup; maxAge must exceed MaxAnalysisTime so a job running
// in another process is never touched. Returns how many were removed.
func CleanStaleJobDirs(base string, maxAge time.Duration) int {
	root := filepath.Join(base, tmpRootName)
	ents, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), "job-") {
			continue
		}
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) < maxAge {
			continue
		}
		if os.RemoveAll(filepath.Join(root, e.Name())) == nil {
			n++
		}
	}
	return n
}

func allFindings(r model.RepoResult) []model.Finding {
	all := append([]model.Finding{}, r.Findings...)
	for _, sm := range r.StateMachines {
		all = append(all, sm.Alerts...)
	}
	if r.Monorepo != nil {
		all = append(all, r.Monorepo.Findings...)
	}
	return all
}

func contentSHA(files map[string][]byte) string {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	h := newHasher()
	for _, p := range paths {
		h.add(p)
		h.add(string(files[p]))
	}
	return "content-" + h.sum()[:12]
}

// WorkspaceData is stored in workspace_results.data. Per-repo results
// (with facts) live in repo_results; sources in repo_files.
type WorkspaceData struct {
	Repos    []RepoVersion   `json:"repos"`
	Topology json.RawMessage `json:"topology"`
	Flows    json.RawMessage `json:"flows"`
	UseCases json.RawMessage `json:"use_cases"`
	Theory   json.RawMessage `json:"theory"`
	Code     json.RawMessage `json:"code"`
	// DataModel is absent in results stored before the «Datos» view.
	DataModel json.RawMessage `json:"data_model,omitempty"`
	// Security and Quality are absent in results stored before those views.
	Security json.RawMessage `json:"security,omitempty"`
	Quality  json.RawMessage `json:"quality,omitempty"`
	// People («Personas») is absent in results stored before that view.
	People json.RawMessage `json:"people,omitempty"`
	// Summary («Resumen» cards) is absent in results stored before that view.
	Summary  json.RawMessage      `json:"summary,omitempty"`
	Delivery *metrics.DeliveryRaw `json:"delivery,omitempty"`
	At       time.Time            `json:"analyzed_at"`
	// Analyzer is the pipeline.Version that made it ("" before it was kept).
	Analyzer string                 `json:"analyzer,omitempty"`
	Extra    map[string]interface{} `json:"extra,omitempty"`
}

// RepoVersion links a workspace result to a repo result.
type RepoVersion struct {
	RepoID    int64  `json:"repo_id"`
	Name      string `json:"name"`
	CommitSHA string `json:"commit_sha"`
}

// MaxResultBytes bounds one stored JSON document (a repo result or the
// workspace result). Postgres refuses a jsonb over ~255 MB with an obscure
// error; this fails earlier with a clear one.
const MaxResultBytes = 192 << 20

// Save persists a workspace analysis in one transaction.
func Save(ctx context.Context, s *store.Store, workspaceID, analysisID int64, ws *pipeline.WorkspaceResult, delivery *metrics.DeliveryRaw) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := s.WithTx(tx)
	aid := pgtype.Int8{Int64: analysisID, Valid: analysisID > 0}
	data := WorkspaceData{Delivery: delivery, At: time.Now(), Analyzer: pipeline.Version}
	if len(ws.Degraded) > 0 {
		data.Extra = map[string]interface{}{"degraded": ws.Degraded}
	}
	var shas []string
	// Two workspaces sharing a repo may save at once: the repos are locked
	// in a fixed order so they queue instead of deadlocking.
	ids := make([]int64, 0, len(ws.Repos))
	for _, r := range ws.Repos {
		ids = append(ids, r.Repo.ID)
	}
	if err := store.LockRepos(ctx, tx, ids); err != nil {
		return err
	}
	for _, r := range ws.Repos {
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if len(b) > MaxResultBytes {
			return fmt.Errorf("el resultado de %s ocupa %d MB y supera el máximo de %d MB", r.Repo.Name, len(b)>>20, MaxResultBytes>>20)
		}
		if err := q.SaveRepoResult(ctx, db.SaveRepoResultParams{RepoID: r.Repo.ID, CommitSha: r.CommitSHA, AnalysisID: aid, Data: JSONBSafe(b)}); err != nil {
			return fmt.Errorf("guardar resultado de %s: %w", r.Repo.Name, err)
		}
		// The sources of this commit are replaced as a whole inside the
		// transaction: readers see the previous set until commit, never a
		// half-deleted one.
		if _, err := tx.Exec(ctx, `DELETE FROM repo_files WHERE repo_id = $1 AND commit_sha = $2`, r.Repo.ID, r.CommitSHA); err != nil {
			return fmt.Errorf("reemplazar las fuentes de %s: %w", r.Repo.Name, err)
		}
		files := ws.Sources[r.Repo.Name]
		paths := make([]string, 0, len(files))
		for path, content := range files {
			if StorablePath(path) && utf8.Valid(content) && bytes.IndexByte(content, 0) < 0 {
				paths = append(paths, path)
			}
		}
		sort.Strings(paths)
		i := 0
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"repo_files"}, []string{"repo_id", "commit_sha", "path", "content"},
			pgx.CopyFromFunc(func() ([]any, error) {
				if i >= len(paths) {
					return nil, nil
				}
				p := paths[i]
				i++
				return []any{r.Repo.ID, r.CommitSHA, p, string(files[p])}, nil
			})); err != nil {
			return fmt.Errorf("guardar las fuentes de %s: %w", r.Repo.Name, err)
		}
		data.Repos = append(data.Repos, RepoVersion{RepoID: r.Repo.ID, Name: r.Repo.Name, CommitSHA: r.CommitSHA})
		shas = append(shas, fmt.Sprintf("%d@%s", r.Repo.ID, r.CommitSHA))
	}
	sort.Strings(shas)
	for k, v := range map[*json.RawMessage]any{&data.Topology: ws.Topology, &data.Flows: ws.Flows, &data.UseCases: ws.UseCases, &data.Theory: ws.Theory, &data.Code: ws.Code, &data.DataModel: ws.DataModel, &data.Security: ws.Security, &data.Quality: ws.Quality, &data.People: ws.People} {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		*k = b
	}
	if b, err := json.Marshal(ws.Summaries); err == nil {
		data.Summary = b
	}
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if len(b) > MaxResultBytes {
		return fmt.Errorf("el resultado del workspace ocupa %d MB y supera el máximo de %d MB", len(b)>>20, MaxResultBytes>>20)
	}
	if _, err := q.SaveWorkspaceResult(ctx, db.SaveWorkspaceResultParams{WorkspaceID: workspaceID, AnalysisID: aid, Shas: strings.Join(shas, ","), Data: JSONBSafe(b)}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// StorablePath reports whether a repo-relative path may be stored and later
// served: valid UTF-8 without NUL or control characters, relative, and with
// no ".." component.
func StorablePath(p string) bool {
	if p == "" || len(p) > 4096 || !utf8.ValidString(p) || !filepath.IsLocal(filepath.FromSlash(p)) || strings.HasPrefix(p, "/") {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

// JSONBSafe removes the \u0000 escapes Postgres rejects in jsonb ("unsupported
// Unicode escape sequence"): a NUL in a commit subject or a string literal
// would otherwise fail the whole save. An escaped backslash followed by
// "u0000" (\\u0000, literal text) is left alone.
func JSONBSafe(b []byte) []byte {
	const esc = `\u0000`
	if !bytes.Contains(b, []byte(esc)) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] == '\\' {
			if bytes.HasPrefix(b[i:], []byte(esc)) {
				i += len(esc) - 1
				continue
			}
			if i+1 < len(b) {
				out = append(out, b[i], b[i+1])
				i++
				continue
			}
		}
		out = append(out, b[i])
	}
	return out
}
