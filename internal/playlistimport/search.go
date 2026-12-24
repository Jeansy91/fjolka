package playlistimport

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// maxFound is the most playlists a search at one service returns.
	maxFound = 20
	// searchTTL is how long an answer of a service is kept.
	searchTTL = 15 * time.Minute
	// maxCachedSearches bounds the kept answers.
	maxCachedSearches = 256
)

// searchTimeout bounds the search at one service (a variable for tests).
var searchTimeout = 6 * time.Second

// What SearchState says about a service.
const (
	SearchReady   = "ready"
	SearchAccount = "account"
)

// SearchResult is a playlist at a service as the web app shows it.
type SearchResult struct {
	Provider     string `json:"provider"`
	ProviderName string `json:"providerName"`
	Ref          string `json:"ref"`
	Name         string `json:"name"`
	// Owner "" and TrackCount 0 mean unknown.
	Owner      string `json:"owner"`
	ImageURL   string `json:"imageUrl"`
	URL        string `json:"url"`
	TrackCount int    `json:"trackCount"`
	// PlaylistID is the person's playlist of an earlier import of the list, else 0.
	PlaylistID int64 `json:"playlistId"`
}

type cachedSearch struct {
	found []Found
	until time.Time
}

// SearchState says whether the person can search at the provider now:
// SearchReady, SearchAccount (they have to connect their account first) or ""
// (it can't be searched, online lookups are off or the state can't be read).
func (s *Service) SearchState(ctx context.Context, userID int64, p Provider) string {
	if _, ok := p.(Searcher); !ok || !s.online {
		return ""
	}
	a, ok := p.(AccountSearcher)
	if !ok {
		return SearchReady
	}
	connected, err := a.Connected(ctx, userID)
	switch {
	case err != nil:
		return ""
	case connected:
		return SearchReady
	}
	return SearchAccount
}

// Search searches the playlists of one service.
func (s *Service) Search(ctx context.Context, userID int64, provider, q string) ([]SearchResult, error) {
	p, ok := s.reg.Get(provider)
	if !ok {
		return nil, ErrNoSearch
	}
	sp, ok := p.(Searcher)
	if !ok {
		return nil, ErrNoSearch
	}
	out := []SearchResult{}
	q = strings.Join(strings.Fields(q), " ")
	if q == "" {
		return out, nil
	}
	if !s.online {
		return nil, ErrOffline
	}
	key := provider + "\x00" + strings.ToLower(q)
	// The account is checked before the cache: a disconnected one gets nothing.
	if a, ok := p.(AccountSearcher); ok {
		connected, err := a.Connected(ctx, userID)
		if err != nil {
			return nil, err
		}
		if !connected {
			return nil, ErrNeedsAccount
		}
		key += "\x00" + strconv.FormatInt(userID, 10)
	}
	found, ok := s.cachedSearch(key)
	if !ok {
		var err error
		if found, err = searchAt(ctx, sp, userID, q); err != nil {
			return nil, err
		}
		s.cacheSearch(key, found)
	}
	if len(found) == 0 {
		return out, nil
	}
	imported, err := s.ImportedRefs(ctx, userID, provider)
	if err != nil {
		return nil, err
	}
	for _, f := range found {
		out = append(out, SearchResult{
			Provider: p.ID(), ProviderName: p.Name(), Ref: f.Ref, Name: f.Name, Owner: f.Owner, ImageURL: f.ImageURL,
			URL: f.URL, TrackCount: f.TrackCount, PlaylistID: imported[f.Ref].PlaylistID,
		})
	}
	return out, nil
}

// searchAt asks the service, for at most searchTimeout, and cleans the answer.
func searchAt(ctx context.Context, p Searcher, userID int64, q string) ([]Found, error) {
	sctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	found, err := p.SearchPlaylists(sctx, userID, q, maxFound)
	if err != nil {
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err() // the person went away
		case errors.Is(err, ErrRateLimited), errors.Is(err, ErrNeedsAccount), errors.Is(err, ErrNoSearch):
			return nil, err
		case errors.Is(sctx.Err(), context.DeadlineExceeded), errors.Is(err, ErrNotFound):
			// A search endpoint that is "not found" is a broken one. The
			// error must not count as anything but unreachable, so it is not wrapped.
			return nil, fmt.Errorf("%w: search: %s", ErrUnreachable, err.Error())
		}
		return nil, err
	}
	var out []Found
	var seen []string
	for _, f := range found {
		f.Name, f.Owner = strings.TrimSpace(f.Name), strings.TrimSpace(f.Owner)
		f.ImageURL, f.URL = safeImage(f.ImageURL), safeImage(f.URL)
		if f.Name == "" || f.Ref == "" || f.URL == "" || slices.Contains(seen, f.Ref) {
			continue
		}
		f.TrackCount = max(f.TrackCount, 0)
		seen = append(seen, f.Ref)
		if out = append(out, f); len(out) == maxFound {
			break
		}
	}
	return out, nil
}

func (s *Service) cachedSearch(key string) ([]Found, bool) {
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	c, ok := s.searches[key]
	if !ok || !s.now().Before(c.until) {
		return nil, false
	}
	return c.found, true
}

// cacheSearch keeps an answer; when full, the expired ones go, then the oldest.
func (s *Service) cacheSearch(key string, found []Found) {
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	if s.searches == nil {
		s.searches = map[string]cachedSearch{}
	}
	now := s.now()
	if _, ok := s.searches[key]; !ok && len(s.searches) >= maxCachedSearches {
		oldest := ""
		for k, c := range s.searches {
			if !now.Before(c.until) {
				delete(s.searches, k)
			} else if oldest == "" || c.until.Before(s.searches[oldest].until) {
				oldest = k
			}
		}
		if len(s.searches) >= maxCachedSearches {
			delete(s.searches, oldest)
		}
	}
	s.searches[key] = cachedSearch{found, now.Add(searchTTL)}
}
