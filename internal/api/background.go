package api

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/arturoeanton/repo-atlas/internal/jobs"
)

// background runs the API's own work that outlives a request (AI
// pre-generation after an analysis, the «Resumen» queue, inline analyses):
//
//   - bounded: at most `slots` AI generations at once, at most maxPending
//     waiting (more are dropped and logged: they are best-effort);
//   - deduplicated: one task per key at a time;
//   - cancellable: every task gets ctx, cancelled by Close, which waits for
//     them (graceful shutdown) — no goroutine outlives the server;
//   - safe: a panic is logged, never kills the process.
type background struct {
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	slots    chan struct{}
	mu       sync.Mutex
	inflight map[string]bool
	pending  int
	closed   bool
	flight   singleflight.Group
}

const maxPending = 64

func newBackground(slots int) *background {
	if slots < 1 {
		slots = 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &background{ctx: ctx, cancel: cancel, slots: make(chan struct{}, slots), inflight: map[string]bool{}}
}

// spawn runs f in a tracked goroutine (no slot, no dedupe). False when closed.
func (b *background) spawn(name string, f func(ctx context.Context)) bool {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return false
	}
	b.wg.Add(1)
	b.mu.Unlock()
	go func() {
		defer b.wg.Done()
		defer func() {
			if r := recover(); r != nil {
				slog.Error("pánico en una tarea de fondo", "task", name, "panic", r, "stack", string(debug.Stack()))
			}
		}()
		f(b.ctx)
	}()
	return true
}

// goKey runs f in the background holding one of the slots, unless a task
// with the same key is already queued or running. Reports whether it was
// scheduled.
func (b *background) goKey(key string, f func(ctx context.Context)) bool {
	b.mu.Lock()
	if b.closed || b.inflight[key] || b.pending >= maxPending {
		full := !b.closed && !b.inflight[key]
		b.mu.Unlock()
		if full {
			slog.Warn("tarea de fondo descartada: cola llena", "task", key)
		}
		return false
	}
	b.inflight[key] = true
	b.pending++
	b.mu.Unlock()
	done := func() {
		b.mu.Lock()
		delete(b.inflight, key)
		b.pending--
		b.mu.Unlock()
	}
	ok := b.spawn(key, func(ctx context.Context) {
		defer done()
		select {
		case b.slots <- struct{}{}:
			defer func() { <-b.slots }()
		case <-ctx.Done():
			return
		}
		f(ctx)
	})
	if !ok {
		done()
	}
	return ok
}

// shared runs f once for concurrent callers with the same key (two users
// asking for the same uncached AI answer, or a request racing the
// pre-generation): the first caller's work is shared. f runs with the
// background context (plus timeout), not the caller's, so a caller that
// disconnects does not fail the others; each caller still stops waiting
// when its own ctx ends.
func (b *background) shared(ctx context.Context, key string, timeout time.Duration, f func(ctx context.Context) (any, error)) (any, error) {
	ch := b.flight.DoChan(key, func() (v any, err error) {
		b.mu.Lock()
		if b.closed {
			b.mu.Unlock()
			return nil, context.Canceled
		}
		b.wg.Add(1)
		b.mu.Unlock()
		defer b.wg.Done()
		defer func() {
			if r := recover(); r != nil {
				slog.Error("pánico en una generación compartida", "key", key, "panic", r)
				err = fmt.Errorf("error interno")
			}
		}()
		fctx, cancel := context.WithTimeout(b.ctx, timeout)
		defer cancel()
		return f(fctx)
	})
	select {
	case r := <-ch:
		return r.Val, r.Err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// close cancels every task and waits for them until ctx ends.
func (b *background) close(ctx context.Context) error {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.cancel()
	done := make(chan struct{})
	go func() { b.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("tareas de fondo sin terminar: %w", ctx.Err())
	}
}

// Close stops the background work (AI pre-generation, summaries, inline
// analyses) and waits for it, up to ctx. Call it after the HTTP server has
// stopped accepting requests.
func (s *Server) Close(ctx context.Context) error { return s.bg.close(ctx) }

// reapEvery throttles the stale-analysis check done on reads.
const reapEvery = 30 * time.Second

// reapStale fails analyses whose process died, at most every reapEvery per
// process (the worker also runs it on a ticker).
func (s *Server) reapStale(ctx context.Context) {
	now := time.Now().UnixNano()
	last := s.lastReap.Load()
	if now-last < int64(reapEvery) || !s.lastReap.CompareAndSwap(last, now) {
		return
	}
	jobs.ReapStale(ctx, s.Store)
}
