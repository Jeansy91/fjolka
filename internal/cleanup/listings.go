// The cache of folder listings that a run keeps, shared with the requests that
// look at files while it works.
package cleanup

import (
	"path/filepath"
	"strings"
	"sync"
)

// listings caches the names in folders between start and stop; outside of that
// it keeps nothing. It is safe for concurrent use. The slices are shared:
// nobody may change them.
//
// Only the running job changes folders, but requests list them at the same
// time, and listing is done without the lock (slow network mount). A listing
// read before a change must not be stored after it: every forget, clear, start
// and stop begins a new generation, and put drops what was read in an older
// one.
type listings struct {
	mu sync.Mutex
	// dirs is keyed by the folder in lower case, then by its spelling; nil
	// while nothing is cached.
	dirs map[string]map[string][]string
	gen  uint64
}

// start begins caching with an empty cache.
func (l *listings) start() { l.reset(map[string]map[string][]string{}) }

// stop ends caching.
func (l *listings) stop() { l.reset(nil) }

func (l *listings) reset(dirs map[string]map[string][]string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.dirs = dirs
	l.gen++
}

// get returns the cached listing of dir. On a miss, gen is what put wants.
func (l *listings) get(dir string) (names []string, gen uint64, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	names, ok = l.dirs[strings.ToLower(dir)][dir]
	return names, l.gen, ok
}

// put stores a listing that was read after get returned gen.
func (l *listings) put(dir string, names []string, gen uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.dirs == nil || gen != l.gen {
		return
	}
	key := strings.ToLower(dir)
	if l.dirs[key] == nil {
		l.dirs[key] = map[string][]string{}
	}
	l.dirs[key][dir] = names
}

// forget drops the listings of the folders that hold the paths.
func (l *listings) forget(paths ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, p := range paths {
		delete(l.dirs, strings.ToLower(filepath.Dir(p)))
	}
	l.gen++
}

// clear drops every listing and goes on caching.
func (l *listings) clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	clear(l.dirs)
	l.gen++
}
