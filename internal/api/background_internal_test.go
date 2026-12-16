package api

import (
	"container/list"
	"context"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
	"github.com/arturoeanton/repo-atlas/internal/jobs"
)

// Two requests for the same uncached AI answer share one generation; a
// caller that gives up does not cancel it for the others.
func TestBackgroundSharedDeduplicates(t *testing.T) {
	b := newBackground(1)
	var calls atomic.Int32
	start := make(chan struct{})
	f := func(ctx context.Context) (any, error) {
		calls.Add(1)
		<-start
		return "ok", nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if v, err := b.shared(context.Background(), "k", time.Minute, f); err != nil || v != "ok" {
				t.Errorf("shared: %v %v", v, err)
			}
		}()
	}
	quit, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.shared(quit, "k", time.Minute, f); err == nil {
		t.Error("un llamador cancelado debería dejar de esperar")
	}
	time.Sleep(50 * time.Millisecond)
	close(start)
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("generaciones: %d, quiero 1", n)
	}
	if err := b.close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// Background tasks are deduplicated by key, bounded by slots, cancelled by
// close (which waits for them) and leave no goroutine behind.
func TestBackgroundBoundedCancellableNoLeak(t *testing.T) {
	before := runtime.NumGoroutine()
	b := newBackground(2)
	var running, peak atomic.Int32
	var ran atomic.Int32
	for i := 0; i < 20; i++ {
		key := fmt.Sprintf("k%d", i%10) // 10 distinct keys, each twice
		b.goKey(key, func(ctx context.Context) {
			ran.Add(1)
			n := running.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			<-ctx.Done() // runs until shutdown
			running.Add(-1)
		})
	}
	b.goKey("panics", func(context.Context) { panic("boom") })
	time.Sleep(100 * time.Millisecond)
	if p := peak.Load(); p > 2 {
		t.Fatalf("tareas simultáneas: %d, quiero ≤ 2", p)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.close(ctx); err != nil {
		t.Fatal(err)
	}
	if r := ran.Load(); r > 10 {
		t.Fatalf("tareas ejecutadas: %d, quiero ≤ 10 (una por clave)", r)
	}
	if b.goKey("late", func(context.Context) {}) || b.spawn("late", func(context.Context) {}) {
		t.Fatal("se aceptó una tarea después de cerrar")
	}
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Fatalf("goroutines: %d antes, %d después de cerrar", before, after)
	}
}

func loaded(id int64, repos ...string) *Loaded {
	l := &Loaded{ResultID: id, Result: &pipeline.WorkspaceResult{Sources: map[string]map[string][]byte{}}}
	for i, r := range repos {
		l.Data.Repos = append(l.Data.Repos, jobs.RepoVersion{RepoID: int64(i + 1), Name: r})
		l.Result.Repos = append(l.Result.Repos, model.RepoResult{Repo: model.RepoRef{ID: int64(i + 1), Name: r}})
	}
	return l
}

// A new analysis of a workspace evicts its older result and the views built
// from it; the cache is an LRU bounded by entries and bytes.
func TestLoaderCacheEvictsAndPurgesViews(t *testing.T) {
	l := &Loader{lru: list.New(), byID: map[int64]*list.Element{}, maxBytes: 1000}
	old := loaded(100, "a", "b")
	l.put(100, 1, old, 10)
	v := restrictLoaded(old, map[string]bool{"a": true})
	if v == old || getView(fmt.Sprintf("%d|b", int64(100))) == nil {
		t.Fatal("la vista filtrada no quedó en caché")
	}
	l.put(101, 1, loaded(101, "a", "b"), 10)
	if l.get(100) != nil {
		t.Fatal("el resultado viejo del workspace sigue en caché")
	}
	if getView(fmt.Sprintf("%d|b", int64(100))) != nil {
		t.Fatal("la vista del resultado viejo sigue en caché")
	}
	// Bytes: a big entry pushes out the least recently used.
	l.put(200, 2, loaded(200), 400)
	l.put(300, 3, loaded(300), 400)
	l.get(101) // touch: 200 is now the LRU
	l.put(400, 4, loaded(400), 400)
	if l.get(200) != nil || l.get(101) == nil || l.get(400) == nil {
		t.Fatal("el LRU por bytes no desalojó el menos usado")
	}
	if n, b := l.cached(); b > 1000 && n > 1 {
		t.Fatalf("caché: %d entradas, %d bytes > 1000", n, b)
	}
	// Entries: never more than maxLoaded.
	for i := int64(0); i < 20; i++ {
		l.put(1000+i, 1000+i, loaded(1000+i), 1)
	}
	if n, _ := l.cached(); n > maxLoaded {
		t.Fatalf("caché: %d entradas > %d", n, maxLoaded)
	}
}

// Concurrent readers, revocations and new analyses (run with -race).
func TestCachesConcurrentAccess(t *testing.T) {
	l := &Loader{lru: list.New(), byID: map[int64]*list.Element{}, maxBytes: 1 << 30}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				id := int64(5000 + i%7)
				x := l.get(id)
				if x == nil {
					x = loaded(id, "a", "b", "c")
					l.put(id, int64(g%3), x, 100)
				}
				allowed := map[string]bool{"a": true, "b": i%2 == 0, "c": i%3 == 0}
				_ = restrictLoaded(x, allowed)
			}
		}(g)
	}
	wg.Wait()
}
