package artistinfo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/artistnames"
	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/job"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

var (
	// ErrRunning is returned when a run is requested while one is active.
	ErrRunning = errors.New("artist info job already running")
	// ErrOffline is returned when online lookups are switched off.
	ErrOffline = errors.New("online lookups are disabled")
)

const (
	// RecheckAfter is how long an artist's information is kept before the
	// job looks again.
	RecheckAfter = 90 * 24 * time.Hour
	batchSize    = 50
	// maxFailures aborts a run after this many failed artists in a row.
	maxFailures = 5
	// maxImageBytes is the largest picture accepted.
	maxImageBytes = 12 << 20
	// sourceLocal marks a picture from the artist folder.
	sourceLocal = "local"
)

// eligible selects the artists the job is for: with a MusicBrainz ID, an
// album and not "Various Artists" (which has no biography).
const eligible = `ar.mbid IS NOT NULL AND ar.mbid <> '` + musicbrainz.VariousArtistsID + `'
	AND EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ar.id)`

// due adds "never looked at, or not for RecheckAfter" to eligible. The
// artist_info table must be joined as i.
var due = fmt.Sprintf(`%s AND (i.artist_id IS NULL OR i.checked_at < now() - interval '%d seconds')`, eligible, int(RecheckAfter.Seconds()))

// Options configure a Service.
type Options struct {
	Pool *pgxpool.Pool
	MB   *musicbrainz.Client
	Wiki *Wiki
	// Fanart may be nil or without a key.
	Fanart *artwork.Fanart
	// Dir holds the downloaded pictures; empty disables storing them.
	Dir string
	// Online is false when lookups are switched off.
	Online bool
	Log    *slog.Logger
}

// Service looks up and stores artist information, and runs the background job.
type Service struct {
	pool   *pgxpool.Pool
	mb     *musicbrainz.Client
	wiki   *Wiki
	fanart *artwork.Fanart
	dir    string
	online bool
	log    *slog.Logger

	runner job.Runner
	// after is called when a run has ended.
	after func(context.Context)
	mu    sync.Mutex
	st    Status

	processed, queued, bios, images, failed atomic.Int64
}

// New creates the service.
func New(o Options) *Service {
	if o.Dir != "" {
		if err := os.MkdirAll(o.Dir, 0o750); err != nil {
			o.Log.Warn("artist picture cache disabled", "dir", o.Dir, "err", err)
			o.Dir = ""
		}
	}
	return &Service{pool: o.Pool, mb: o.MB, wiki: o.Wiki, fanart: o.Fanart, dir: o.Dir, online: o.Online, log: o.Log}
}

// OnFinish sets a function that is called after every run that was not
// cancelled, for follow-up jobs. Set it before the first Start.
func (s *Service) OnFinish(fn func(context.Context)) { s.after = fn }

// File returns the path of a stored picture by its file name, or "" if the
// name is empty or there is no cache directory.
func (s *Service) File(name string) string {
	if s == nil || s.dir == "" || name == "" {
		return ""
	}
	return filepath.Join(s.dir, filepath.Base(name))
}

// Counts describe the library's artist information.
type Counts struct {
	// Eligible artists have a MusicBrainz ID and an album.
	Eligible int `json:"eligible"`
	// WithBio and WithImage have a biography and a picture.
	WithBio   int `json:"withBio"`
	WithImage int `json:"withImage"`
	// Pending artists are waiting for the job.
	Pending int `json:"pending"`
}

// Status describes the job and the library's artist information.
type Status struct {
	Online     bool       `json:"online"`
	Running    bool       `json:"running"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Current    string     `json:"current,omitempty"`
	Processed  int64      `json:"processed"`
	Queued     int64      `json:"queued"`
	// Bios and Images count the artists that got a biography or a new
	// picture in this run.
	Bios    int64  `json:"biosNow"`
	Images  int64  `json:"imagesNow"`
	Failed  int64  `json:"failed"`
	Error   string `json:"error,omitempty"`
	Artists Counts `json:"artists"`
}

// Status returns the progress of the current or last run with the counts.
func (s *Service) Status(ctx context.Context) (Status, error) {
	s.mu.Lock()
	st := s.st
	s.mu.Unlock()
	st.Online = s.online
	st.Running = s.runner.Running()
	if st.Running {
		st.Processed, st.Queued = s.processed.Load(), s.queued.Load()
		st.Bios, st.Images, st.Failed = s.bios.Load(), s.images.Load(), s.failed.Load()
	}
	err := s.pool.QueryRow(ctx, `
		SELECT count(*),
		       count(*) FILTER (WHERE i.bio_de IS NOT NULL OR i.bio_en IS NOT NULL),
		       count(*) FILTER (WHERE i.image_path IS NOT NULL),
		       count(*) FILTER (WHERE `+due+`)
		  FROM artists ar LEFT JOIN artist_info i ON i.artist_id = ar.id
		 WHERE `+eligible).Scan(&st.Artists.Eligible, &st.Artists.WithBio, &st.Artists.WithImage, &st.Artists.Pending)
	if err != nil {
		return st, err
	}
	// Artists that only wait for their names count too, when they can be
	// looked up at all.
	if !s.online {
		return st, nil
	}
	names, err := s.namesDue(ctx)
	for _, n := range names {
		if !n.due {
			st.Artists.Pending++
		}
	}
	return st, err
}

// Start runs the job in the background. It returns ErrRunning if a run is
// active and ErrOffline if online lookups are disabled.
func (s *Service) Start(ctx context.Context) error {
	if !s.online {
		return ErrOffline
	}
	return s.runner.Start(ErrRunning, func() func() {
		if err := s.run(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("artist info job failed", "err", err)
		}
		return nil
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

type artistRow struct {
	id   int64
	name string
	mbid string
}

func (s *Service) run(ctx context.Context) (err error) {
	start := time.Now()
	for _, c := range []*atomic.Int64{&s.processed, &s.queued, &s.bios, &s.images, &s.failed} {
		c.Store(0)
	}
	s.mu.Lock()
	s.st = Status{StartedAt: &start}
	s.mu.Unlock()
	defer func() {
		end := time.Now()
		st := Status{StartedAt: &start, FinishedAt: &end, Processed: s.processed.Load(), Queued: s.queued.Load(),
			Bios: s.bios.Load(), Images: s.images.Load(), Failed: s.failed.Load()}
		if err != nil && ctx.Err() == nil {
			st.Error = err.Error()
		}
		s.mu.Lock()
		s.st = st
		s.mu.Unlock()
		if err == nil {
			s.log.Info("artist info job finished", "took", end.Sub(start).Round(time.Second),
				"processed", st.Processed, "bios", st.Bios, "images", st.Images, "failed", st.Failed)
		}
		s.sweep(context.WithoutCancel(ctx))
		// Part of run, unlike the follow-ups of other jobs: it also comes after
		// Run and after errors, while the job still counts as running.
		if s.after != nil && ctx.Err() == nil {
			s.after(ctx)
		}
	}()

	var todo int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM artists ar LEFT JOIN artist_info i ON i.artist_id = ar.id WHERE `+due).Scan(&todo); err != nil {
		return err
	}
	names, err := s.namesDue(ctx)
	if err != nil {
		return err
	}
	for _, n := range names {
		// Due ones are counted already, and looked up as such.
		if !n.due {
			todo++
		}
	}
	s.queued.Store(todo)
	if todo == 0 {
		return nil
	}
	s.log.Info("artist info job started", "queued", todo)

	l := &lookups{failed: map[string]bool{}}
	defer func() {
		// Names looked up since the last merge are applied, also after errors.
		if l.saved && ctx.Err() == nil {
			err = errors.Join(err, artistnames.Reconcile(ctx, s.pool))
		}
	}()

	// IDs that several rows share first: these may be artists that are listed
	// twice now.
	if err := s.lookUpNames(ctx, l, names, true); err != nil {
		return err
	}
	if l.saved {
		if err := artistnames.Reconcile(ctx, s.pool); err != nil {
			return err
		}
		l.saved = false
	}

	var last int64
	for {
		batch, err := s.batch(ctx, last)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}
		for _, a := range batch {
			last = a.id
			s.setCurrent(a.name)
			saved, err := s.process(ctx, a)
			l.saved = l.saved || saved
			if err != nil {
				l.failed[a.mbid] = true
			}
			if err := s.count(ctx, l, a.name, err, false); err != nil {
				return err
			}
		}
	}

	// The names of artists whose information is still fresh.
	if names, err = s.namesDue(ctx); err != nil {
		return err
	}
	return s.lookUpNames(ctx, l, names, false)
}

// lookups is the state of one run.
type lookups struct {
	fails int // failed artists in a row
	saved bool
	// failed are the IDs that are not tried a second time.
	failed map[string]bool
}

// count books one lookup. It returns an error when the run is to end. A lookup
// that comes on top of the normal work (extra) only counts for giving up: the
// artist is booked when its turn comes.
func (s *Service) count(ctx context.Context, l *lookups, artist string, err error, extra bool) error {
	if !extra {
		s.processed.Add(1)
	}
	if err == nil {
		l.fails = 0
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !extra {
		s.failed.Add(1)
	}
	l.fails++
	s.log.Warn("artist info lookup failed", "artist", artist, "err", err)
	if l.fails >= maxFailures {
		return fmt.Errorf("giving up after %d failed artists in a row: %w", maxFailures, err)
	}
	return nil
}

// nameRow is an ID whose names are to be looked up.
type nameRow struct {
	mbid, name string
	// shared says several artist rows have the ID, due that one of them is
	// looked up by the normal work anyway.
	shared, due bool
}

// namesDue lists the IDs of artists with an album, or shared by several rows,
// whose names were never looked up. Later the normal work refreshes them; IDs
// without an album artist are refreshed here.
func (s *Service) namesDue(ctx context.Context) ([]nameRow, error) {
	const album = `bool_or(EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ar.id))`
	rows, err := s.pool.Query(ctx, `
		SELECT ar.mbid::text, min(ar.name), count(*) > 1, bool_or(`+due+`)
		  FROM artists ar
		  LEFT JOIN artist_info i ON i.artist_id = ar.id
		  LEFT JOIN artist_names_checked c ON c.mbid = ar.mbid
		 WHERE ar.mbid IS NOT NULL AND ar.mbid <> '`+musicbrainz.VariousArtistsID+`'
		 GROUP BY ar.mbid, c.checked_at
		HAVING (count(*) > 1 OR `+album+`)
		   AND (c.checked_at IS NULL OR c.checked_at < now() - make_interval(secs => $1) AND NOT `+album+`)
		 ORDER BY min(ar.id)`, RecheckAfter.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (nameRow, error) {
		var n nameRow
		err := row.Scan(&n.mbid, &n.name, &n.shared, &n.due)
		return n, err
	})
}

// lookUpNames asks MusicBrainz once per ID for its names, without the rest of
// the information. With sharedOnly the IDs of one row are left for later.
func (s *Service) lookUpNames(ctx context.Context, l *lookups, names []nameRow, sharedOnly bool) error {
	for _, n := range names {
		if sharedOnly && !n.shared || l.failed[n.mbid] {
			continue
		}
		s.setCurrent(n.name)
		a, err := s.mb.ArtistWithLinks(ctx, n.mbid)
		switch {
		case errors.Is(err, musicbrainz.ErrNotFound):
			err = artistnames.MarkChecked(ctx, s.pool, n.mbid)
		case err == nil:
			if err = artistnames.Save(ctx, s.pool, n.mbid, *a); err == nil {
				l.saved = true
			}
		}
		if err != nil {
			l.failed[n.mbid] = true
		}
		if err := s.count(ctx, l, n.name, err, n.due); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) batch(ctx context.Context, after int64) ([]artistRow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT ar.id, ar.name, ar.mbid::text
		  FROM artists ar LEFT JOIN artist_info i ON i.artist_id = ar.id
		 WHERE ar.id > $1 AND `+due+` ORDER BY ar.id LIMIT $2`, after, batchSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []artistRow
	for rows.Next() {
		var a artistRow
		if err := rows.Scan(&a.id, &a.name, &a.mbid); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// info is the stored information of one artist.
type info struct {
	qid, website               string
	bio, wikipedia             map[string]string // by language
	imgSource, imgPath, imgURL string
	imgCredit, background      string
	imgRev                     int
}

func (s *Service) load(ctx context.Context, id int64) (info, error) {
	in := info{bio: map[string]string{}, wikipedia: map[string]string{}}
	var bioDE, bioEN, wpDE, wpEN string
	err := s.pool.QueryRow(ctx, `
		SELECT coalesce(wikidata_qid, ''), coalesce(bio_de, ''), coalesce(bio_en, ''), coalesce(wikipedia_de_url, ''),
		       coalesce(wikipedia_en_url, ''), coalesce(website, ''), coalesce(image_source, ''), coalesce(image_path, ''),
		       coalesce(image_url, ''), coalesce(image_credit_url, ''), image_rev, coalesce(background_url, '')
		  FROM artist_info WHERE artist_id = $1`, id).Scan(&in.qid, &bioDE, &bioEN, &wpDE, &wpEN, &in.website,
		&in.imgSource, &in.imgPath, &in.imgURL, &in.imgCredit, &in.imgRev, &in.background)
	if errors.Is(err, pgx.ErrNoRows) {
		return in, nil
	}
	in.bio["de"], in.bio["en"], in.wikipedia["de"], in.wikipedia["en"] = bioDE, bioEN, wpDE, wpEN
	return in, err
}

func (s *Service) save(ctx context.Context, id int64, in info) error {
	const keep = `(artist_info.image_source = 'local' OR excluded.image_source = 'local') IS TRUE`
	_, err := s.pool.Exec(ctx, `
		INSERT INTO artist_info (artist_id, wikidata_qid, bio_de, bio_en, wikipedia_de_url, wikipedia_en_url, website,
		                         image_source, image_path, image_url, image_credit_url, image_rev, background_url, checked_at)
		VALUES ($1, nullif($2, ''), nullif($3, ''), nullif($4, ''), nullif($5, ''), nullif($6, ''), nullif($7, ''),
		        nullif($8, ''), nullif($9, ''), nullif($10, ''), nullif($11, ''), $12, nullif($13, ''), now())
		ON CONFLICT (artist_id) DO UPDATE SET
		       wikidata_qid = excluded.wikidata_qid,
		       bio_de = coalesce(excluded.bio_de, artist_info.bio_de), bio_en = coalesce(excluded.bio_en, artist_info.bio_en),
		       wikipedia_de_url = coalesce(excluded.wikipedia_de_url, artist_info.wikipedia_de_url),
		       wikipedia_en_url = coalesce(excluded.wikipedia_en_url, artist_info.wikipedia_en_url),
		       website = excluded.website, background_url = excluded.background_url,
		       -- A picture from the artist folder belongs to package artistfiles,
		       -- which may change it while this job runs.
		       image_source = CASE WHEN `+keep+` THEN artist_info.image_source ELSE excluded.image_source END,
		       image_path = CASE WHEN `+keep+` THEN artist_info.image_path ELSE excluded.image_path END,
		       image_url = CASE WHEN `+keep+` THEN artist_info.image_url ELSE excluded.image_url END,
		       image_credit_url = CASE WHEN `+keep+` THEN artist_info.image_credit_url ELSE excluded.image_credit_url END,
		       image_rev = CASE WHEN `+keep+` THEN artist_info.image_rev ELSE excluded.image_rev END,
		       -- A local picture that went away meanwhile leaves the artist due.
		       checked_at = CASE WHEN excluded.image_source = 'local' AND artist_info.image_source IS DISTINCT FROM 'local'
		                         THEN artist_info.checked_at ELSE excluded.checked_at END`,
		id, in.qid, in.bio["de"], in.bio["en"], in.wikipedia["de"], in.wikipedia["en"], in.website,
		in.imgSource, in.imgPath, in.imgURL, in.imgCredit, in.imgRev, in.background)
	return err
}

// process looks up one artist and stores the result. Things that were found
// before but are missing now stay as they were. Network trouble is returned
// and leaves the artist due; "nothing there" is a result and is remembered.
// saved reports whether the artist's names were stored.
func (s *Service) process(ctx context.Context, a artistRow) (saved bool, err error) {
	in, err := s.load(ctx, a.id)
	if err != nil {
		return false, err
	}
	var rels []musicbrainz.Relation
	mbArtist, err := s.mb.ArtistWithLinks(ctx, a.mbid)
	switch {
	case errors.Is(err, musicbrainz.ErrNotFound):
		if err := artistnames.MarkChecked(ctx, s.pool, a.mbid); err != nil {
			return false, err
		}
	case err != nil:
		return false, err
	default:
		rels = mbArtist.Relations
		// The same answer has the names; they are kept even if the rest fails.
		if err := artistnames.Save(ctx, s.pool, a.mbid, *mbArtist); err != nil {
			return false, err
		}
		saved = true
	}

	titles := WikipediaTitles(rels)
	website := Homepage(rels)
	qid := WikidataID(rels)
	if qid != "" {
		ent, err := s.wiki.Entity(ctx, qid)
		switch {
		case errors.Is(err, ErrNotFound):
		case err != nil:
			return saved, err
		default:
			for lang, t := range ent.Titles { // sitelinks are newer than MusicBrainz' links
				titles[lang] = t
			}
			if ent.Website != "" {
				website = ent.Website
			}
		}
		in.qid = qid
	}
	if website != "" {
		in.website = website
	}

	var pics []wikiImage
	for _, lang := range languages {
		if titles[lang] == "" {
			continue
		}
		sum, err := s.wiki.Summary(ctx, lang, titles[lang])
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return saved, err
		}
		in.bio[lang], in.wikipedia[lang] = sum.Extract, sum.PageURL
		pics = append(pics, wikiImage{URL: sum.ImageURL, PageURL: sum.PageURL})
	}
	hasBio := in.bio["de"] != "" || in.bio["en"] != ""

	var fan artwork.ArtistImages
	if s.fanart.Enabled() {
		if fan, err = s.fanart.ArtistImages(ctx, a.mbid); err != nil {
			return saved, err
		}
	}
	if bg, ok := bestFanart(fan.Backgrounds); ok {
		in.background = upgradeFanart(bg.URL)
	}

	newImage := false
	// A picture from the artist folder wins, nothing is downloaded then.
	if c, ok := chooseImage(a.mbid, fan.Thumbs, pics); ok && in.imgSource != sourceLocal {
		changed, err := s.useImage(ctx, &in, c)
		if err != nil {
			return saved, err
		}
		newImage = changed
	}
	if err := s.save(ctx, a.id, in); err != nil {
		return saved, err
	}
	if hasBio {
		s.bios.Add(1)
	}
	if newImage {
		s.images.Add(1)
	}
	return saved, nil
}

// useImage downloads the chosen picture into the stored information. A
// picture that can't be used (not allowed, gone, not an image) is skipped
// and the old one stays; network trouble is returned. It reports whether
// the stored picture changed.
func (s *Service) useImage(ctx context.Context, in *info, c Choice) (bool, error) {
	if s.dir == "" {
		return false, nil
	}
	if c.Source == SourceWikipedia && !s.wiki.AllowedImage(c.URL) {
		s.log.Warn("artist picture skipped: unexpected host", "url", c.URL)
		return false, nil
	}
	path := in.imgPath
	if c.URL != in.imgURL || path == "" || !fileExists(s.File(path)) {
		name, err := s.download(ctx, c.URL)
		var se *StatusError
		switch {
		case errors.Is(err, ErrNotImage), errors.Is(err, ErrNotFound), errors.As(err, &se) && se.Code != http.StatusTooManyRequests:
			s.log.Warn("artist picture skipped", "url", c.URL, "err", err)
			return false, nil
		case err != nil:
			return false, err
		}
		path = name
	}
	changed := path != in.imgPath
	if changed {
		in.imgRev++
	}
	in.imgSource, in.imgPath, in.imgURL, in.imgCredit = c.Source, path, c.URL, c.CreditURL
	return changed, nil
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// download stores the picture at url in the cache directory and returns its
// file name, derived from the content.
func (s *Service) download(ctx context.Context, url string) (string, error) {
	b, err := s.wiki.Download(ctx, url, maxImageBytes)
	if err != nil {
		return "", err
	}
	ext := ""
	switch http.DetectContentType(b) {
	case "image/jpeg":
		ext = ".jpg"
	case "image/png":
		ext = ".png"
	case "image/webp":
		ext = ".webp"
	default:
		return "", ErrNotImage
	}
	sum := sha256.Sum256(b)
	name := hex.EncodeToString(sum[:])[:24] + ext
	path := filepath.Join(s.dir, name)
	if fileExists(path) {
		return name, nil
	}
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(s.dir, ".download-*")
	if err != nil {
		return "", err
	}
	_, werr := tmp.Write(b)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return "", errors.Join(werr, cerr)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return name, nil
}

// sweep deletes pictures no artist uses any more.
func (s *Service) sweep(ctx context.Context) {
	artwork.SweepUnused(ctx, s.pool, s.dir, `
		SELECT image_path FROM artist_info WHERE image_path IS NOT NULL
		UNION SELECT a->>'image_path' FROM cleanup_undo u, jsonb_array_elements(u.data->'rows'->'artist_info') a
		       WHERE u.op = 'album' AND a->>'image_path' IS NOT NULL`)
}
