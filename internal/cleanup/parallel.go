// Items that rewrite or read one file each are worked on by several workers:
// on a network mount most of the time is waiting.
package cleanup

import (
	"context"
	"strconv"
	"sync"
)

// parallel reports whether the items of a category only concern their own file.
func parallel(category string) bool {
	switch category {
	case CatTags, CatFill, CatContainers, CatLyrics:
		return true
	}
	return false
}

// lock keeps other workers off what key names until the returned func is called.
func (r *runner) lock(key string) (unlock func()) {
	m, _ := r.locks.LoadOrStore(key, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// do carries out one item. The outcome is empty when the run was stopped before
// the item was settled: it stays as it was.
func (r *runner) do(ctx context.Context, it pendingItem) outcome {
	if ctx.Err() != nil {
		return outcome{}
	}
	if it.trackID > 0 {
		defer r.lock("track:" + strconv.FormatInt(it.trackID, 10))()
	}
	if r.s.itemHook != nil {
		defer r.s.itemHook(it)()
	}
	out := r.apply(ctx, it)
	if ctx.Err() != nil && out.status != StatusApplied {
		return outcome{}
	}
	return out
}

// each carries out the items and reports every outcome, one at a time, so report
// needs no lock. It stops handing out items when ctx is cancelled and returns
// when the workers have finished theirs.
func (r *runner) each(ctx context.Context, items []pendingItem, report func(pendingItem, outcome)) {
	workers := 1
	if parallel(r.category) {
		workers = max(r.s.workers, 1)
	}
	if workers == 1 {
		for _, it := range items {
			if ctx.Err() != nil {
				return
			}
			report(it, r.do(ctx, it))
		}
		return
	}
	type result struct {
		it  pendingItem
		out outcome
	}
	in := make(chan pendingItem)
	out := make(chan result)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for it := range in {
				out <- result{it, r.do(ctx, it)}
			}
		})
	}
	go func() {
		defer close(out)
		defer wg.Wait()
		defer close(in)
		for _, it := range items {
			if ctx.Err() != nil {
				return
			}
			in <- it
		}
	}()
	for res := range out {
		report(res.it, res.out)
	}
}
