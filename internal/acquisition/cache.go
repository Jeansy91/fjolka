package acquisition

import (
	"encoding/json"
	"strconv"
	"sync"
	"time"
)

const (
	// searchTTL is how long a search answer is used again.
	searchTTL = time.Hour
	// maxSearches is how many answers are kept; the oldest goes first.
	maxSearches = 300
)

// searchCache keeps answers of the search sources in memory, so repeating a
// search (going back, paging) costs no request. It holds them encoded: every
// get gives the caller a copy of their own. It only ever holds what the source
// said; library and request states are read fresh from the database. The zero
// value is ready for use and safe for concurrent use.
type searchCache struct {
	mu      sync.Mutex
	entries map[string]searchEntry
}

type searchEntry struct {
	at   time.Time
	data []byte
}

func cacheKey(kind, query string, limit int) string {
	return kind + "\x00" + strconv.Itoa(limit) + "\x00" + query
}

// get decodes the answer stored under key into out and reports whether there
// was one younger than searchTTL.
func (c *searchCache) get(key string, now time.Time, out any) bool {
	c.mu.Lock()
	e, ok := c.entries[key]
	c.mu.Unlock()
	return ok && now.Sub(e.at) < searchTTL && json.Unmarshal(e.data, out) == nil
}

// put stores a successful answer.
func (c *searchCache) put(key string, now time.Time, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]searchEntry{}
	}
	if _, ok := c.entries[key]; !ok && len(c.entries) >= maxSearches {
		oldest := ""
		var at time.Time
		for k, e := range c.entries {
			if oldest == "" || e.at.Before(at) {
				oldest, at = k, e.at
			}
		}
		delete(c.entries, oldest)
	}
	c.entries[key] = searchEntry{at: now, data: data}
}
