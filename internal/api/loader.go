package api

import (
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/singleflight"

	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/importance"
	"github.com/arturoeanton/repo-atlas/internal/analysis/inspect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
	"github.com/arturoeanton/repo-atlas/internal/analysis/summary"
	"github.com/arturoeanton/repo-atlas/internal/jobs"
	"github.com/arturoeanton/repo-atlas/internal/metrics"
	"github.com/arturoeanton/repo-atlas/internal/store"
)

// Loaded is a workspace analysis in memory.
type Loaded struct {
	ResultID int64
	Data     jobs.WorkspaceData
	Result   *pipeline.WorkspaceResult
}

// Loader reads workspace results (and their sources) once and caches them
// by workspace_results.id: a new analysis produces a new id, and loading it
// evicts the older results of the same workspace (and their filtered views).
// The cache is an LRU bounded by entries and by bytes (sources dominate);
// concurrent cold loads of the same result are done once (singleflight).
type Loader struct {
	st       *store.Store
	mu       sync.Mutex
	lru      *list.List // of *loaderEntry, most recent first
	byID     map[int64]*list.Element
	bytes    int64
	maxBytes int64
	flight   singleflight.Group
}

type loaderEntry struct {
	id, ws int64
	l      *Loaded
	size   int64
}

// NewLoader builds a loader (LOADER_CACHE_MB bounds its memory, default 1024).
func NewLoader(st *store.Store) *Loader {
	mb := int64(1024)
	if n, err := strconv.ParseInt(os.Getenv("LOADER_CACHE_MB"), 10, 64); err == nil && n > 0 {
		mb = n
	}
	return &Loader{st: st, lru: list.New(), byID: map[int64]*list.Element{}, maxBytes: mb << 20}
}

const maxLoaded = 8

// Latest loads the newest result of a workspace (nil when never analyzed).
func (l *Loader) Latest(ctx context.Context, workspaceID int64) (*Loaded, error) {
	// Only the id first: the row's data can be tens of MB and is not needed
	// when the result is cached (every request goes through here).
	var id int64
	err := l.st.Pool.QueryRow(ctx, `SELECT id FROM workspace_results WHERE workspace_id = $1 ORDER BY id DESC LIMIT 1`, workspaceID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if x := l.get(id); x != nil {
		return x, nil
	}
	// One load per result however many requests arrive at once; it does not
	// depend on the first caller staying connected.
	v, err, _ := l.flight.Do(strconv.FormatInt(id, 10), func() (any, error) {
		if x := l.get(id); x != nil {
			return x, nil
		}
		lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		x, size, err := l.load(lctx, id)
		if err != nil {
			return nil, err
		}
		l.put(id, workspaceID, x, size)
		return x, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*Loaded), nil
}

func (l *Loader) get(id int64) *Loaded {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, ok := l.byID[id]; ok {
		l.lru.MoveToFront(e)
		return e.Value.(*loaderEntry).l
	}
	return nil
}

func (l *Loader) put(id, ws int64, x *Loaded, size int64) {
	l.mu.Lock()
	var evicted []int64
	// A newer result of the workspace makes the older ones stale.
	for e := l.lru.Front(); e != nil; {
		next := e.Next()
		if en := e.Value.(*loaderEntry); en.ws == ws && en.id < id {
			evicted = append(evicted, l.remove(e))
		}
		e = next
	}
	l.byID[id] = l.lru.PushFront(&loaderEntry{id: id, ws: ws, l: x, size: size})
	l.bytes += size
	for l.lru.Len() > 1 && (l.lru.Len() > maxLoaded || l.bytes > l.maxBytes) {
		evicted = append(evicted, l.remove(l.lru.Back()))
	}
	l.mu.Unlock()
	purgeViews(evicted)
}

func (l *Loader) remove(e *list.Element) int64 {
	en := l.lru.Remove(e).(*loaderEntry)
	delete(l.byID, en.id)
	l.bytes -= en.size
	return en.id
}

// cached reports the number of cached results and their estimated bytes.
func (l *Loader) cached() (int, int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lru.Len(), l.bytes
}

func (l *Loader) load(ctx context.Context, id int64) (*Loaded, int64, error) {
	var raw []byte
	if err := l.st.Pool.QueryRow(ctx, `SELECT data FROM workspace_results WHERE id = $1`, id).Scan(&raw); err != nil {
		return nil, 0, err
	}
	size := int64(len(raw))
	var data jobs.WorkspaceData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, 0, fmt.Errorf("resultado corrupto: %w", err)
	}
	res := &pipeline.WorkspaceResult{Sources: map[string]map[string][]byte{}}
	for _, rv := range data.Repos {
		var b []byte
		var r model.RepoResult
		err := l.st.Pool.QueryRow(ctx, `SELECT data FROM repo_results WHERE repo_id = $1 AND commit_sha = $2`, rv.RepoID, rv.CommitSHA).Scan(&b)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, 0, err
		}
		if len(b) > 0 {
			if err := json.Unmarshal(b, &r); err != nil {
				return nil, 0, err
			}
		}
		size += int64(len(b))
		res.Repos = append(res.Repos, r)
		files := map[string][]byte{}
		fr, err := l.st.Pool.Query(ctx, `SELECT path, content FROM repo_files WHERE repo_id = $1 AND commit_sha = $2`, rv.RepoID, rv.CommitSHA)
		if err != nil {
			return nil, 0, err
		}
		for fr.Next() {
			var p, c string
			if err := fr.Scan(&p, &c); err != nil {
				fr.Close()
				return nil, 0, err
			}
			files[p] = []byte(c)
			size += int64(len(p) + len(c))
		}
		fr.Close()
		if err := fr.Err(); err != nil {
			return nil, 0, err
		}
		res.Sources[rv.Name] = files
	}
	if err := unmarshalAll(map[*json.RawMessage]any{&data.Topology: &res.Topology, &data.Flows: &res.Flows, &data.UseCases: &res.UseCases, &data.Theory: &res.Theory, &data.Code: &res.Code, &data.DataModel: &res.DataModel, &data.Security: &res.Security, &data.Quality: &res.Quality, &data.People: &res.People}); err != nil {
		return nil, 0, err
	}
	// «Resumen» cards: built from the stored results when they predate the view.
	if len(data.Summary) > 0 {
		_ = json.Unmarshal(data.Summary, &res.Summaries)
	}
	if len(res.Summaries) != len(res.Repos) {
		res.Summaries = summary.BuildAll(res.Repos, res.Sources, res.DataModel, res.Topology, res.Theory)
	}
	res.DataModel.Normalize() // results stored before the «Datos» view have none
	// Results stored before «Seguridad»/«Calidad» have none: empty lists, score null.
	res.Security.Normalize(inspect.KindSecurity)
	res.Quality.Normalize(inspect.KindQuality)
	// Results stored before «Personas» have no people data (empty lists).
	for i := range res.People.Repos {
		res.People.Repos[i].Normalize()
	}
	if res.Flows == nil {
		res.Flows = []flows.Flow{}
	}
	return &Loaded{ResultID: id, Data: data, Result: res}, size, nil
}

func unmarshalAll(m map[*json.RawMessage]any) error {
	for raw, out := range m {
		if len(*raw) == 0 {
			continue
		}
		if err := json.Unmarshal(*raw, out); err != nil {
			return err
		}
	}
	return nil
}

// keep the imports used by helper types referenced from handlers.
var (
	_ importance.Theory
	_ metrics.CodeHealth
)
