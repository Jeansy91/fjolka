package artwork

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/coverfile"
	"github.com/jeansy91/fjolka/internal/job"
	"github.com/jeansy91/fjolka/internal/safehttp"
	"github.com/jeansy91/fjolka/internal/settings"
)

var (
	// ErrRunning is returned when a run is requested while one is active.
	ErrRunning = errors.New("artwork job already running")
	// ErrOffline is returned when online lookups are switched off.
	ErrOffline = errors.New("online lookups are disabled")
	// ErrNoAlbum means the album doesn't exist.
	ErrNoAlbum = errors.New("album not found")
	// ErrNoCandidate means the picked image isn't offered (any more).
	ErrNoCandidate = errors.New("cover candidate not found")
	// ErrNoLocal means the album has no cover in the music folder.
	ErrNoLocal = errors.New("album has no local cover")
	// ErrBadMaxSize means the maximum cover size isn't one of MaxSizes.
	ErrBadMaxSize = errors.New("unsupported maximum cover size")
	// ErrNoCache means there is no directory to store downloads in.
	ErrNoCache = errors.New("no cache directory for artwork")
)

const (
	// RetryAfter is how long "nothing clean found" is remembered.
	RetryAfter = 30 * 24 * time.Hour
	// maxDownload is the largest image accepted.
	maxDownload = 12 << 20
	batchSize   = 50
	// maxFailures aborts a run after this many failed albums in a row.
	maxFailures = 5
	// candidateTTL is how long a live candidate list is reused.
	candidateTTL = 10 * time.Minute
	// incompleteTTL is how long a list with unknown sizes is shown again.
	// Previews and picks keep using it for candidateTTL.
	incompleteTTL = time.Minute
	maxCached     = 64

	preferenceKey = "artwork.preference"
	// LocalID is the ID of the local cover among the candidates.
	LocalID = "local"
)

// Options configure a Service.
type Options struct {
	Pool     *pgxpool.Pool
	Finder   *Finder
	Settings *settings.Store
	// Dir holds downloaded covers; empty disables storing online art.
	Dir string
	// MusicDir is the library root, where the local covers are.
	MusicDir string
	// Online is false when lookups are switched off.
	Online bool
	Log    *slog.Logger
	HTTP   *http.Client
	// Version is shown in the User-Agent.
	Version string
}

// Service finds, chooses and stores album covers, and runs the background job.
type Service struct {
	pool   *pgxpool.Pool
	finder *Finder
	set    *settings.Store
	dir    string
	covers coverfile.Locator
	online bool
	log    *slog.Logger
	http   *http.Client
	ua     string

	runner    job.Runner
	shrinking atomic.Bool
	shrinkSt  ShrinkStatus
	mu        sync.Mutex
	st        Status
	after     func(context.Context)
	cache     map[cacheKey]cached
	// probeCap caps the size probes of one source (probeTotal).
	probeCap time.Duration

	processed, queued, chosen, clean, failed atomic.Int64
}

type cached struct {
	at    time.Time
	cands []Candidate
	// incomplete: a size couldn't be read, so listings try again soon.
	incomplete bool
}

// New creates the service.
func New(o Options) *Service {
	hc := o.HTTP
	if hc == nil {
		// Image URLs come from upstream data: never connect to internal hosts.
		hc = safehttp.New(30*time.Second, nil)
	}
	if o.Dir != "" {
		if err := os.MkdirAll(o.Dir, 0o750); err != nil {
			o.Log.Warn("artwork cache disabled", "dir", o.Dir, "err", err)
			o.Dir = ""
		}
	}
	musicDir := o.MusicDir
	if abs, err := filepath.Abs(musicDir); err == nil && musicDir != "" {
		musicDir = abs
	}
	return &Service{covers: coverfile.Locator{CacheDir: o.Dir, MusicDir: musicDir}, pool: o.Pool, finder: o.Finder, set: o.Settings, dir: o.Dir, online: o.Online, log: o.Log, http: hc, ua: userAgent(o.Version),
		cache: map[cacheKey]cached{}, probeCap: probeTotal}
}

// OnFinish sets a function that Start calls in the background after every
// run that wasn't cancelled, for follow-up jobs such as artist info. Set
// it before the first Start.
func (s *Service) OnFinish(fn func(context.Context)) { s.after = fn }

// Online reports whether online lookups are enabled.
func (s *Service) Online() bool { return s.online }

// FanartEnabled reports whether a fanart.tv key is set.
func (s *Service) FanartEnabled() bool { return s.finder != nil && s.finder.Fanart.Enabled() }

// Dir returns the directory of the downloaded covers, "" if there is none.
func (s *Service) Dir() string {
	if s == nil {
		return ""
	}
	return s.dir
}

// File returns the path of a stored cover by its file name, or "" if the
// name is empty or there is no cache directory.
func (s *Service) File(name string) string {
	if s == nil || s.dir == "" || name == "" {
		return ""
	}
	return filepath.Join(s.dir, filepath.Base(name))
}

// Preference returns the server-wide cover preference.
func (s *Service) Preference(ctx context.Context) (Preference, error) {
	v, err := s.set.Get(ctx, preferenceKey, string(DefaultPreference))
	if err != nil {
		return DefaultPreference, err
	}
	if p, err := ParsePreference(v); err == nil {
		return p, nil
	}
	return DefaultPreference, nil
}

// SetPreference stores the preference. When it changes, earlier automatic
// decisions are dropped (picks by an admin stay) and the job starts again
// for the albums that need a decision.
func (s *Service) SetPreference(ctx context.Context, bg context.Context, p Preference) error {
	old, err := s.Preference(ctx)
	if err != nil {
		return err
	}
	if err := s.set.Set(ctx, preferenceKey, string(p)); err != nil {
		return err
	}
	if old == p {
		return nil
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE albums SET art_rev = art_rev + (art_path IS NOT NULL)::int,
		       art_source = NULL, art_path = NULL, art_url = NULL, art_release_mbid = NULL,
		       art_clean = NULL, art_checked_at = NULL
		 WHERE NOT art_manual AND (art_source IS NOT NULL OR art_checked_at IS NOT NULL)`); err != nil {
		return err
	}
	if err := s.Start(bg); err != nil && !errors.Is(err, ErrRunning) && !errors.Is(err, ErrOffline) {
		return err
	}
	return nil
}

// dueSQL selects the albums the job looks at for a preference: matched to a
// release group, not picked by hand, and never checked or (after
// RetryAfter) still without a cover known to have no logo.
func dueSQL(p Preference) string {
	const base = `al.release_group_mbid IS NOT NULL AND NOT al.art_manual`
	retry := fmt.Sprintf(`now() - interval '%d seconds'`, int(RetryAfter.Seconds()))
	switch p {
	case PrefLocal:
		return `false`
	case PrefFill:
		return base + ` AND al.cover_path IS NULL AND al.art_path IS NULL AND
			(al.art_checked_at IS NULL OR al.art_checked_at < ` + retry + `)`
	default:
		return base + ` AND (al.art_checked_at IS NULL OR
			(al.art_clean IS NOT TRUE AND al.art_checked_at < ` + retry + `))`
	}
}

// Counts describe the library's artwork.
type Counts struct {
	// Eligible albums have a release group.
	Eligible int `json:"eligible"`
	// Online albums use a downloaded cover.
	Online int `json:"online"`
	// Clean albums use a cover known to have no Parental Advisory logo.
	Clean int `json:"clean"`
	// Manual albums were picked by an admin.
	Manual int `json:"manual"`
	// Pending albums are waiting for the job.
	Pending int `json:"pending"`
}

// Status describes the artwork job and the library's covers.
type Status struct {
	Online     bool       `json:"online"`
	Fanart     bool       `json:"fanart"`
	Preference Preference `json:"preference"`
	Running    bool       `json:"running"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Current    string     `json:"current,omitempty"`
	Processed  int64      `json:"processed"`
	Queued     int64      `json:"queued"`
	// Chosen and Clean count the online covers picked in this run, and how
	// many of them are known to have no Parental Advisory logo.
	Chosen int64  `json:"chosenNow"`
	Clean  int64  `json:"cleanNow"`
	Failed int64  `json:"failed"`
	Error  string `json:"error,omitempty"`
	Albums Counts `json:"albums"`
	// Shrink is the pass that downscales stored covers.
	Shrink ShrinkStatus `json:"shrink"`
}

// Status returns the progress of the current or last run with the counts.
func (s *Service) Status(ctx context.Context) (Status, error) {
	s.mu.Lock()
	st := s.st
	st.Shrink = s.shrinkSt
	s.mu.Unlock()
	st.Online, st.Fanart = s.online, s.FanartEnabled()
	st.Running = s.runner.Running()
	if st.Running {
		st.Processed, st.Queued = s.processed.Load(), s.queued.Load()
		st.Chosen, st.Clean, st.Failed = s.chosen.Load(), s.clean.Load(), s.failed.Load()
	}
	pref, err := s.Preference(ctx)
	if err != nil {
		return st, err
	}
	st.Preference = pref
	err = s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE al.release_group_mbid IS NOT NULL),
		       count(*) FILTER (WHERE al.art_path IS NOT NULL),
		       count(*) FILTER (WHERE al.art_path IS NOT NULL AND al.art_clean),
		       count(*) FILTER (WHERE al.art_manual),
		       count(*) FILTER (WHERE `+dueSQL(pref)+`)
		  FROM albums al`).Scan(&st.Albums.Eligible, &st.Albums.Online, &st.Albums.Clean, &st.Albums.Manual, &st.Albums.Pending)
	return st, err
}

// Start runs the job in the background. It returns ErrRunning if a run is
// active and ErrOffline if online lookups are disabled.
func (s *Service) Start(ctx context.Context) error {
	if !s.online {
		return ErrOffline
	}
	return s.runner.Start(ErrRunning, func() func() {
		err := s.run(ctx)
		return func() {
			if err != nil && ctx.Err() == nil {
				s.log.Error("artwork job failed", "err", err)
			}
			// The follow-up also comes after a failed job.
			if s.after != nil && ctx.Err() == nil {
				s.after(ctx)
			}
		}
	})
}

// Run does the job synchronously, for tests.
func (s *Service) Run(ctx context.Context) error {
	if !s.online {
		return ErrOffline
	}
	return s.runner.Run(ErrRunning, func() error { return s.run(ctx) })
}

func (s *Service) setCurrent(c string) {
	s.mu.Lock()
	s.st.Current = c
	s.mu.Unlock()
}

type albumRow struct {
	id     int64
	title  string
	artist string
	// sortName is the MusicBrainz sort name from catalog_artists, "" if unknown.
	sortName string
	rg, mbid string
	hasLocal bool
	manual   bool
	artPath  string
	artURL   string
	artClean *bool
	// artSource and rev are only read for the cover picker (see album).
	artSource string
	rev       int
}

const albumSelect = `
	SELECT al.id, al.title, ar.name, coalesce(al.release_group_mbid::text, ''), coalesce(al.mbid::text, ''),
	       al.cover_path IS NOT NULL, al.art_manual, coalesce(al.art_path, ''), coalesce(al.art_url, ''), al.art_clean
	  FROM albums al JOIN artists ar ON ar.id = al.artist_id`

func scanAlbumRow(row pgx.Row) (albumRow, error) {
	var a albumRow
	err := row.Scan(&a.id, &a.title, &a.artist, &a.rg, &a.mbid, &a.hasLocal, &a.manual, &a.artPath, &a.artURL, &a.artClean)
	return a, err
}

func (s *Service) run(ctx context.Context) (err error) {
	start := time.Now()
	for _, c := range []*atomic.Int64{&s.processed, &s.queued, &s.chosen, &s.clean, &s.failed} {
		c.Store(0)
	}
	s.mu.Lock()
	s.st = Status{StartedAt: &start}
	s.mu.Unlock()
	defer func() {
		end := time.Now()
		st := Status{StartedAt: &start, FinishedAt: &end, Processed: s.processed.Load(), Queued: s.queued.Load(),
			Chosen: s.chosen.Load(), Clean: s.clean.Load(), Failed: s.failed.Load()}
		if err != nil && ctx.Err() == nil {
			st.Error = err.Error()
		}
		s.mu.Lock()
		s.st = st
		s.mu.Unlock()
		if err == nil {
			s.log.Info("artwork job finished", "took", end.Sub(start).Round(time.Second),
				"processed", st.Processed, "online", st.Chosen, "clean", st.Clean, "failed", st.Failed)
		}
		s.sweep(context.WithoutCancel(ctx))
	}()

	pref, err := s.Preference(ctx)
	if err != nil {
		return err
	}
	var todo int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM albums al WHERE `+dueSQL(pref)).Scan(&todo); err != nil {
		return err
	}
	s.queued.Store(todo)
	if todo == 0 {
		return nil
	}
	s.log.Info("artwork job started", "queued", todo, "preference", pref)

	var last int64
	fails := 0
	for {
		rows, err := s.pool.Query(ctx, albumSelect+` WHERE al.id > $1 AND `+dueSQL(pref)+` ORDER BY al.id LIMIT $2`, last, batchSize)
		if err != nil {
			return err
		}
		var batch []albumRow
		for rows.Next() {
			a, err := scanAlbumRow(rows)
			if err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, a)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		for _, a := range batch {
			last = a.id
			s.setCurrent(a.artist + " – " + a.title)
			_, err := s.process(ctx, a, pref, a.artURL)
			s.processed.Add(1)
			if err == nil {
				fails = 0
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.failed.Add(1)
			fails++
			s.log.Warn("artwork lookup failed", "album", a.artist+" – "+a.title, "err", err)
			if fails >= maxFailures {
				return fmt.Errorf("giving up after %d failed albums in a row: %w", maxFailures, err)
			}
		}
	}
}

// process decides the cover of one album by looking online and stores it.
// current is the URL of the online cover chosen automatically before, "" if
// there is none (see Decide).
func (s *Service) process(ctx context.Context, a albumRow, pref Preference, current string) (Decision, error) {
	var cands []Candidate
	if pref != PrefLocal && a.rg != "" && (pref != PrefFill || !a.hasLocal) {
		var err error
		cands, err = s.finder.Find(ctx, Query{ReleaseGroup: a.rg, Release: a.mbid})
		if err != nil {
			return Decision{}, err
		}
	}
	return s.apply(ctx, a, Decide(pref, a.hasLocal, current, cands))
}

// apply stores an automatic decision. It never touches albums picked by hand.
func (s *Service) apply(ctx context.Context, a albumRow, d Decision) (Decision, error) {
	st := artState{}
	switch d.Kind {
	case UseOnline:
		c := d.Candidate
		st = artState{source: c.Source, url: c.URL, release: c.ReleaseMBID, clean: c.Clean}
		if a.artPath != "" && a.artURL == c.URL && s.File(a.artPath) != "" && fileExists(s.File(a.artPath)) {
			st.path = a.artPath
		} else {
			limit, err := s.MaxSize(ctx)
			if err != nil {
				return d, err
			}
			name, err := s.download(ctx, downloadURL(c, limit), limit)
			if err != nil {
				return d, err
			}
			st.path = name
		}
		s.chosen.Add(1)
		if c.Clean != nil && *c.Clean {
			s.clean.Add(1)
		}
	case KeepLocal:
		st = artState{source: SourceLocal}
	}
	return d, s.store(ctx, a.id, st, false)
}

type artState struct {
	source, path, url, release string
	clean                      *bool
}

// store records the art of an album and bumps its revision when the stored
// image changed. force replaces a manual pick (and marks the result as one);
// without it manual picks are left alone.
func (s *Service) store(ctx context.Context, id int64, st artState, force bool) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE albums SET art_rev = art_rev + (art_path IS DISTINCT FROM $3)::int,
		       art_source = $2, art_path = $3, art_url = $4, art_release_mbid = $5::uuid, art_clean = $6,
		       art_checked_at = now(), art_manual = $7
		 WHERE id = $1 AND (NOT art_manual OR $7)`,
		id, nullable(st.source), nullable(st.path), nullable(st.url), nullable(st.release), st.clean, force)
	return err
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func fileExists(p string) bool {
	fi, err := os.Stat(p) //nolint:gosec // callers pass paths inside the artwork cache dir
	return err == nil && fi.Mode().IsRegular()
}

// download stores the image at url in the cache directory and returns its
// file name. An image longer than limit pixels (0 = no limit) is downscaled
// first and only the small file is kept. The name is derived from the content, so the same image is
// stored once and a different image gets a new name.
func (s *Service) download(ctx context.Context, url string, limit int) (string, error) {
	if s.dir == "" {
		return "", ErrNoCache
	}
	b, _, err := s.fetch(ctx, url, maxDownload)
	if err != nil {
		return "", err
	}
	if small, ok := shrink(b, limit); ok {
		b = small
	}
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return "", err
	}
	return s.writeFile(b)
}

// fetch downloads up to limit bytes. Redirects (the Cover Art Archive sends
// images to archive.org) are followed.
func (s *Service) fetch(ctx context.Context, url string, limit int64) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", errors.New("artwork: bad image url")
	}
	req.Header.Set("User-Agent", s.ua)
	res, err := s.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", fmt.Errorf("artwork: download: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("artwork: download: %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, "", fmt.Errorf("artwork: download: %w", err)
	}
	if int64(len(b)) > limit {
		return nil, "", fmt.Errorf("artwork: image larger than %d MB", limit>>20)
	}
	return b, http.DetectContentType(b), nil
}

// sweep deletes downloaded covers no album uses any more. Retouched covers
// (retouch proposals and, for accepted ones, the original to restore) live in
// the same directory and are kept too, as are those of deleted albums that can
// still be restored.
func (s *Service) sweep(ctx context.Context) {
	SweepUnused(ctx, s.pool, s.dir, `
		SELECT art_path FROM albums WHERE art_path IS NOT NULL
		UNION SELECT image_path FROM cover_retouch WHERE image_path IS NOT NULL
		UNION SELECT base_path FROM cover_retouch WHERE status = 'accepted' AND base_path IS NOT NULL
		UNION SELECT a->>'art_path' FROM cleanup_undo u, jsonb_array_elements(u.data->'albums') a
		       WHERE u.op = 'album' AND a->>'art_path' IS NOT NULL
		UNION SELECT p.name FROM cleanup_undo u, jsonb_array_elements(u.data->'rows'->'cover_retouch') c,
		       LATERAL (VALUES (c->>'image_path'), (c->>'base_path')) p(name)
		       WHERE u.op = 'album' AND p.name IS NOT NULL`)
}
