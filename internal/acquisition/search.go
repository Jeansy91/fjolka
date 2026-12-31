package acquisition

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/downloadclient"
	"github.com/jeansy91/fjolka/internal/prowlarr"
	"github.com/jeansy91/fjolka/internal/release"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

var (
	// ErrExpired means a result is no longer cached; search again.
	ErrExpired = errors.New("the search result has expired, search again")
	// ErrActiveDownload means the album is being downloaded already.
	ErrActiveDownload = errors.New("the album is being downloaded already")
	// ErrNotCancellable means a download can't be cancelled any more.
	ErrNotCancellable = errors.New("the download is already imported or being imported")
)

// UpstreamError wraps a failure of Prowlarr or a download client; the
// message is safe to show to admins (it contains no URLs or keys).
type UpstreamError struct{ Err error }

func (e *UpstreamError) Error() string { return e.Err.Error() }
func (e *UpstreamError) Unwrap() error { return e.Err }

// wantedRow is what searching needs to know about a wanted album.
type wantedRow struct {
	MBID        string
	Title       string
	Artist      string
	Year        int
	Kind        string
	Compilation bool
	Live        bool
	ProfileID   *int64
	Attempts    int
	Status      string
	// Upgrade: the album is in the library, the search is for a better copy.
	Upgrade bool
	// Minutes and Editions describe the album in the library an upgrade
	// replaces: its playing time and the edition words of its title.
	Minutes  int
	Editions []string
}

func (w wantedRow) release() release.Wanted {
	return release.Wanted{Artist: w.Artist, Title: w.Title, Year: w.Year, Kind: w.Kind, Compilation: w.Compilation, Live: w.Live, Minutes: w.Minutes, AtLeast: w.Upgrade, Editions: w.Editions}
}

func (s *Service) wantedRow(ctx context.Context, mbid string) (wantedRow, error) {
	var w wantedRow
	var primary, date string
	var secondary []string
	err := s.pool.QueryRow(ctx, `
		SELECT w.release_group_mbid::text, w.title, w.artist_name, w.primary_type, w.first_release_date,
		       coalesce(c.secondary_types, '{}'), w.quality_profile_id, w.search_attempts, w.status, w.upgrade
		  FROM wanted_albums w LEFT JOIN catalog_release_groups c ON c.mbid = w.release_group_mbid
		 WHERE w.release_group_mbid = $1`, mbid).
		Scan(&w.MBID, &w.Title, &w.Artist, &primary, &date, &secondary, &w.ProfileID, &w.Attempts, &w.Status, &w.Upgrade)
	if errors.Is(err, pgx.ErrNoRows) {
		return w, ErrNotFound
	}
	if err != nil {
		return w, err
	}
	switch k := strings.ToLower(primary); k {
	case "album", "ep", "single":
		w.Kind = k
	}
	if len(date) >= 4 {
		fmt.Sscanf(date[:4], "%d", &w.Year) //nolint:errcheck // no year stays 0
	}
	for _, t := range secondary {
		switch strings.ToLower(t) {
		case "compilation", "soundtrack", "mixtape/street", "dj-mix":
			w.Compilation = true
		case "live":
			w.Live = true
		}
	}
	return w, nil
}

// profileFor returns the profile an album uses.
func (s *Service) profileFor(ctx context.Context, w wantedRow) (Profile, error) {
	if w.ProfileID != nil {
		p, err := s.profile(ctx, *w.ProfileID)
		if err == nil || !errors.Is(err, ErrNotFound) {
			return p, err
		}
	}
	p, err := s.profile(ctx, 0)
	if errors.Is(err, ErrNotFound) { // nothing configured at all: allow everything lossless
		return Profile{Name: "default", Formats: []string{release.FLAC24, release.FLAC, release.ALAC}, Cutoff: release.FLAC, MinSeeders: 1, PreferExplicit: true, MaxSizePercent: 100}, nil
	}
	return p, err
}

var reQueryJunk = regexp.MustCompile(`[\[\(\{][^\]\)\}]*[\]\)\}]|[^\p{L}\p{N}\s]+`)

func queryWords(s string) string {
	return strings.Join(strings.Fields(reQueryJunk.ReplaceAllString(textnorm.Fold(s), " ")), " ")
}

// queries are the search texts for an album: artist and title, then the
// title alone (some indexers handle long queries badly).
func queries(w wantedRow) []string {
	title := queryWords(w.Title)
	if title == "" {
		title = queryWords(w.Artist)
	}
	artist := queryWords(w.Artist)
	var out []string
	if artist != "" && artist != "various artists" {
		out = append(out, artist+" "+title)
	}
	if len(out) == 0 || title != out[0] {
		out = append(out, title)
	}
	return out
}

// scored is a release with the verdict of the matcher.
type scored struct {
	Rel     prowlarr.Release
	Res     release.Result
	Blocked bool
}

func (c scored) seeders() int {
	if c.Rel.Seeders == nil {
		return 0
	}
	return *c.Rel.Seeders
}

func releaseKey(indexerID int, guid string) string { return fmt.Sprintf("%d\x00%s", indexerID, guid) }

// evaluate scores releases and orders them best first.
func evaluate(w wantedRow, p Profile, rels []prowlarr.Release, blocked blocklist) []scored {
	out := make([]scored, 0, len(rels))
	seen := map[string]bool{}
	for _, r := range rels {
		key := releaseKey(r.IndexerID, r.GUID)
		if seen[key] {
			continue
		}
		seen[key] = true
		res := release.Evaluate(w.release(), release.Candidate{
			Title: r.Title, Size: r.Size, Torrent: r.Torrent(), Seeders: r.Seeders, Categories: r.CategoryIDs(),
		}, p.release())
		sc := scored{Rel: r, Res: res, Blocked: blocked.has(r)}
		if sc.Blocked {
			sc.Res.Rejections = append(sc.Res.Rejections, release.Rejection{Code: release.Blocklisted})
		}
		out = append(out, sc)
	}
	release.Sort(out, func(c scored) release.Result { return c.Res }, scored.seeders)
	return out
}

func accepted(list []scored) int {
	n := 0
	for _, c := range list {
		if c.Res.Accepted() {
			n++
		}
	}
	return n
}

// find asks Prowlarr for an album. Without all=true the second query (the
// title alone) is only used when the first finds nothing usable; with it the
// queries run at the same time. partial is true when a query failed and the
// list therefore may lack releases; err is set when that left nothing at all.
func (s *Service) find(ctx context.Context, pc *prowlarr.Client, w wantedRow, p Profile, blocked blocklist, all bool) (list []scored, partial bool, err error) {
	qs := queries(w)
	got := make([][]prowlarr.Release, len(qs))
	errs := make([]error, len(qs))
	if all {
		var wg sync.WaitGroup
		for i, q := range qs {
			wg.Go(func() { got[i], errs[i] = pc.Search(ctx, q, prowlarr.CategoryAudio) })
		}
		wg.Wait()
	}
	var rels []prowlarr.Release
	var firstErr error
	for i, q := range qs {
		if !all {
			if i > 0 && accepted(list) > 0 {
				break
			}
			got[i], errs[i] = pc.Search(ctx, q, prowlarr.CategoryAudio)
		}
		if errs[i] != nil {
			partial = true
			if firstErr == nil {
				firstErr = errs[i]
			}
			if ctx.Err() != nil && !all {
				break
			}
			continue
		}
		// In the order of the queries, so the result doesn't depend on timing.
		rels = append(rels, got[i]...)
		list = evaluate(w, p, rels, blocked)
	}
	if len(list) == 0 && firstErr != nil {
		return nil, true, firstErr
	}
	return list, partial, nil
}

// Candidate is a search result as shown to admins. It has no download
// link: Prowlarr's links carry its API key.
type Candidate struct {
	GUID        string     `json:"guid"`
	IndexerID   int        `json:"indexerId"`
	Indexer     string     `json:"indexer"`
	Title       string     `json:"title"`
	Protocol    string     `json:"protocol"`
	Size        int64      `json:"size"`
	Seeders     *int       `json:"seeders"`
	Leechers    *int       `json:"leechers"`
	PublishedAt *time.Time `json:"publishedAt"`
	Format      string     `json:"format"`
	FormatLabel string     `json:"formatLabel"`
	Score       int        `json:"score"`
	// Edition is "clean" or "explicit" when the title says so, else "".
	Edition    string              `json:"edition"`
	Accepted   bool                `json:"accepted"`
	Rejections []release.Rejection `json:"rejections"`
}

// ReleaseSearch is the outcome of an interactive search.
type ReleaseSearch struct {
	Queries []string    `json:"queries"`
	Profile Profile     `json:"profile"`
	Results []Candidate `json:"results"`
}

func candidate(c scored) Candidate {
	out := Candidate{
		GUID: c.Rel.GUID, IndexerID: c.Rel.IndexerID, Indexer: c.Rel.Indexer, Title: c.Rel.Title, Protocol: c.Rel.Protocol,
		Size: c.Rel.Size, Seeders: c.Rel.Seeders, Leechers: c.Rel.Leechers, Format: c.Res.Info.Format,
		Score: c.Res.Score, Edition: c.Res.Edition.String(), Accepted: c.Res.Accepted(), Rejections: c.Res.Rejections,
	}
	if out.Rejections == nil {
		out.Rejections = []release.Rejection{}
	}
	if out.Format != "" {
		out.FormatLabel = release.Label(out.Format)
	}
	if !c.Rel.PublishDate.IsZero() {
		t := c.Rel.PublishDate
		out.PublishedAt = &t
	}
	return out
}

// searchCacheTTL is how long the results of an interactive search can be
// grabbed; Prowlarr itself keeps them for 30 minutes.
const searchCacheTTL = 25 * time.Minute

type cachedSearch struct {
	at       time.Time
	releases map[string]scored
}

// SearchAlbum searches for a wanted album and returns every result with its
// score and the reasons it was rejected (interactive search, admins).
func (s *Service) SearchAlbum(ctx context.Context, mbid string) (ReleaseSearch, error) {
	mbid, err := NormalizeID(mbid)
	if err != nil {
		return ReleaseSearch{}, err
	}
	w, err := s.wantedRow(ctx, mbid)
	if err != nil {
		return ReleaseSearch{}, err
	}
	pc, err := s.prowlarrClient(ctx)
	if err != nil {
		return ReleaseSearch{}, err
	}
	p, err := s.profileFor(ctx, w)
	if err != nil {
		return ReleaseSearch{}, err
	}
	blocked, err := s.blocklist(ctx, mbid)
	if err != nil {
		return ReleaseSearch{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	if w.Upgrade {
		if err := s.describeUpgrade(ctx, &w); err != nil {
			return ReleaseSearch{}, err
		}
	}
	list, _, err := s.find(ctx, pc, w, p, blocked, true)
	if err != nil {
		return ReleaseSearch{}, &UpstreamError{err}
	}
	res := ReleaseSearch{Queries: queries(w), Profile: p, Results: make([]Candidate, 0, len(list))}
	cache := cachedSearch{at: s.now(), releases: make(map[string]scored, len(list))}
	for _, c := range list {
		res.Results = append(res.Results, candidate(c))
		cache.releases[releaseKey(c.Rel.IndexerID, c.Rel.GUID)] = c
	}
	s.mu.Lock()
	if s.searches == nil {
		s.searches = map[string]cachedSearch{}
	}
	for k, v := range s.searches { // forget old searches
		if s.now().Sub(v.at) > searchCacheTTL {
			delete(s.searches, k)
		}
	}
	s.searches[mbid] = cache
	s.mu.Unlock()
	return res, nil
}

// Grab sends a result of the last interactive search to a download client.
func (s *Service) Grab(ctx context.Context, mbid string, indexerID int, guid string) (Download, error) {
	mbid, err := NormalizeID(mbid)
	if err != nil {
		return Download{}, err
	}
	w, err := s.wantedRow(ctx, mbid)
	if err != nil {
		return Download{}, err
	}
	s.mu.Lock()
	c, ok := s.searches[mbid].releases[releaseKey(indexerID, guid)]
	fresh := s.now().Sub(s.searches[mbid].at) <= searchCacheTTL
	s.mu.Unlock()
	if !ok || !fresh {
		return Download{}, ErrExpired
	}
	d, err := s.grabInstead(ctx, w, c)
	if err != nil {
		return Download{}, err
	}
	s.Kick()
	return d, nil
}

// grabInstead grabs a release an admin chose. A download of the album that
// waits for a decision about its import (the only live one) gives way: it is
// discarded, and removed from its client once the new release was sent. When
// sending fails it waits for the decision again.
func (s *Service) grabInstead(ctx context.Context, w wantedRow, c scored) (Download, error) {
	var old clientItem
	var indexerID int
	var guid string
	err := s.pool.QueryRow(ctx, `SELECT indexer_id, guid, `+clientItemCols+` FROM downloads WHERE release_group_mbid = $1 AND status = 'import_blocked'`, w.MBID).
		Scan(&indexerID, &guid, &old.id, &old.protocol, &old.client, &old.ref, &old.path, &old.title)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.grab(ctx, w, c, true)
	}
	if err != nil {
		return Download{}, err
	}
	// Don't discard anything when the release can't be sent anywhere.
	if clients, err := s.enabledClients(ctx, c.Rel.Protocol); err != nil {
		return Download{}, err
	} else if len(clients) == 0 {
		return Download{}, ErrNoClient
	}
	if _, err := s.prowlarrClient(ctx); err != nil {
		return Download{}, err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE downloads SET status = 'failed', error = $2, updated_at = $3 WHERE id = $1 AND status = 'import_blocked'`, old.id, errDiscarded, s.now())
	if err != nil {
		return Download{}, err
	}
	if tag.RowsAffected() == 0 { // the import was decided meanwhile
		return Download{}, ErrActiveDownload
	}
	again := indexerID == c.Rel.IndexerID && guid == c.Rel.GUID
	if again { // the client must forget the release before it takes it again
		s.removeDropped(ctx, []clientItem{old})
	}
	d, err := s.grab(ctx, w, c, true)
	if err != nil {
		if !again {
			if _, rerr := s.pool.Exec(context.WithoutCancel(ctx), `UPDATE downloads SET status = 'import_blocked', error = '' WHERE id = $1 AND status = 'failed'`, old.id); rerr != nil {
				s.log.Warn("could not restore the download that waited for a decision", "id", old.id, "err", rerr)
			}
		}
		return Download{}, err
	}
	if !again {
		s.removeDropped(ctx, []clientItem{old})
	}
	return d, nil
}

// grab sends a release to the first working client for its protocol and
// records the download.
func (s *Service) grab(ctx context.Context, w wantedRow, c scored, manual bool) (Download, error) {
	rel := c.Rel
	clients, err := s.enabledClients(ctx, rel.Protocol)
	if err != nil {
		return Download{}, err
	}
	if len(clients) == 0 {
		return Download{}, ErrNoClient
	}
	pc, err := s.prowlarrClient(ctx)
	if err != nil {
		return Download{}, err
	}

	// Reserve the album first: the unique index lets only one download per
	// album through, whether it comes from the job or from an admin.
	var id int64
	err = s.pool.QueryRow(ctx, `
		INSERT INTO downloads (release_group_mbid, title, guid, indexer_id, indexer, protocol, format, score, size, manual, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11) RETURNING id`,
		w.MBID, rel.Title, rel.GUID, rel.IndexerID, rel.Indexer, rel.Protocol, c.Res.Info.Format, c.Res.Score, rel.Size, manual, s.now()).Scan(&id)
	if isUnique(err) {
		return Download{}, ErrActiveDownload
	}
	if err != nil {
		return Download{}, err
	}
	// drop undoes the reservation when the problem isn't the release's fault.
	drop := func() { _, _ = s.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM downloads WHERE id = $1`, id) }

	file, err := pc.Fetch(ctx, rel)
	if err != nil {
		if errors.Is(err, prowlarr.ErrBadRelease) {
			s.failDownload(ctx, id, "the indexer didn't return a usable file")
		} else {
			drop()
		}
		return Download{}, &UpstreamError{err}
	}
	req := downloadclient.AddRequest{Title: rel.Title, File: file.Data, Magnet: file.Magnet, InfoHash: rel.InfoHash, Tag: tagFor(id)}
	var lastErr error
	for _, cl := range clients {
		api, err := s.connect(cl)
		if err != nil {
			lastErr = err
			continue
		}
		req.Category, req.SavePath = cl.Category, cl.SavePath
		addCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		ref, err := api.Add(addCtx, req)
		cancel()
		if errors.Is(err, downloadclient.ErrRefused) {
			s.failDownload(ctx, id, err.Error())
			return Download{}, &UpstreamError{err}
		}
		if err != nil {
			s.log.Warn("download client did not take the release", "client", cl.Name, "err", err)
			lastErr = err
			continue
		}
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return Download{}, err
		}
		defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
		if _, err := tx.Exec(ctx, `UPDATE downloads SET client_id = $2, client_name = $3, client_ref = $4, updated_at = $5 WHERE id = $1`,
			id, cl.ID, cl.Name, ref, s.now()); err != nil {
			return Download{}, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE wanted_albums SET status = 'downloading', status_detail = '', search_attempts = 0, last_searched_at = $2,
			       next_search_at = NULL, status_changed_at = $2 WHERE release_group_mbid = $1`, w.MBID, s.now()); err != nil {
			return Download{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return Download{}, err
		}
		s.log.Info("sent release to download client", "album", w.Title, "release", rel.Title, "client", cl.Name, "format", c.Res.Info.Format)
		return s.download(ctx, id)
	}
	drop()
	if lastErr == nil {
		lastErr = ErrNoClient
	}
	return Download{}, &UpstreamError{fmt.Errorf("send to download client: %w", lastErr)}
}

func (s *Service) failDownload(ctx context.Context, id int64, reason string) {
	_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE downloads SET status = 'failed', error = $2, updated_at = $3 WHERE id = $1`, id, reason, s.now())
}
