// Package scanner keeps the database in sync with the music folder.
//
// A scan walks the library, skips files whose size and modification time are
// unchanged, reads tags of new or changed files in parallel and writes them in
// batches. Files that disappeared are removed, then album totals are refreshed.
package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/artistnames"
	"github.com/jeansy91/fjolka/internal/db"
	"github.com/jeansy91/fjolka/internal/job"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

// ErrRunning is returned when a scan is requested while one is in progress.
var ErrRunning = errors.New("scan already running")

const batchSize = 250

// Status describes the current or most recent scan.
type Status struct {
	Running    bool       `json:"running"`
	Full       bool       `json:"full"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Seen       int64      `json:"seen"`
	Added      int64      `json:"added"`
	Updated    int64      `json:"updated"`
	Removed    int64      `json:"removed"`
	Failed     int64      `json:"failed"`
	Error      string     `json:"error,omitempty"`
}

type Scanner struct {
	pool    *pgxpool.Pool
	root    string
	workers int
	log     *slog.Logger

	runner job.Runner // held while a scan runs or scans are held back
	// after is called when a scan started with Start has ended.
	after  func(context.Context)
	mu     sync.Mutex
	status Status

	seen, added, updated, removed, failed atomic.Int64
}

func New(pool *pgxpool.Pool, root string, workers int, log *slog.Logger) *Scanner {
	if workers < 1 {
		workers = 1
	}
	return &Scanner{pool: pool, root: root, workers: workers, log: log}
}

// OnFinish sets a function that Start calls in the background after every
// scan that ended without error. Set it before the first Start.
func (s *Scanner) OnFinish(fn func(context.Context)) { s.after = fn }

// Status returns a snapshot of the scan progress.
func (s *Scanner) Status() Status {
	s.mu.Lock()
	st := s.status
	s.mu.Unlock()
	if st.Running {
		st.Seen, st.Added, st.Updated = s.seen.Load(), s.added.Load(), s.updated.Load()
		st.Removed, st.Failed = s.removed.Load(), s.failed.Load()
	}
	return st
}

// Start runs a scan in the background. It returns ErrRunning if one is active.
func (s *Scanner) Start(ctx context.Context, full bool) error {
	return s.runner.Start(ErrRunning, func() func() {
		err := s.run(ctx, full, "")
		return func() {
			// Unlike the other jobs, also logged when ctx was cancelled.
			if err != nil {
				s.log.Error("library scan failed", "err", err)
			} else if s.after != nil && ctx.Err() == nil {
				s.after(ctx)
			}
		}
	})
}

// Hold keeps scans from starting until the returned function is called, so
// files can be moved without a scan mistaking them for deleted ones. It returns
// ErrRunning if a scan is active; scans that are asked for meanwhile get
// ErrRunning too.
func (s *Scanner) Hold() (release func(), err error) {
	if !s.runner.TryAcquire() {
		return nil, ErrRunning
	}
	return s.runner.Release, nil
}

// Busy reports whether a scan is running or scans are held back with Hold.
func (s *Scanner) Busy() bool { return s.runner.Running() }

// Run scans synchronously. It returns ErrRunning if a scan is active.
func (s *Scanner) Run(ctx context.Context, full bool) error {
	return s.runner.Run(ErrRunning, func() error { return s.run(ctx, full, "") })
}

// RunPath scans one folder of the library synchronously, for example the
// album folder an import just filled. Only files below dir are added, updated
// or removed. It returns ErrRunning if a scan is active.
func (s *Scanner) RunPath(ctx context.Context, dir string) error { return s.runPath(ctx, dir, false) }

// RescanPath is RunPath, but reads every file again, also those that haven't changed:
// the way to pick up a folder image that appeared next to them.
func (s *Scanner) RescanPath(ctx context.Context, dir string) error { return s.runPath(ctx, dir, true) }

func (s *Scanner) runPath(ctx context.Context, dir string, full bool) error {
	root, err := filepath.Abs(s.root)
	if err != nil {
		return err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(root, dir); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%q is outside the music folder", dir)
	}
	return s.runner.Run(ErrRunning, func() error { return s.run(ctx, full, dir) })
}

type known struct {
	id      int64
	size    int64
	mtimeUS int64
	cover   string
}

// run scans the whole library, or only the folder sub (an absolute path
// inside it) when sub is set.
func (s *Scanner) run(ctx context.Context, full bool, sub string) (err error) {
	start := time.Now()
	s.seen.Store(0)
	s.added.Store(0)
	s.updated.Store(0)
	s.removed.Store(0)
	s.failed.Store(0)
	s.mu.Lock()
	s.status = Status{Running: true, Full: full, StartedAt: &start}
	s.mu.Unlock()

	defer func() {
		end := time.Now()
		st := Status{
			Full: full, StartedAt: &start, FinishedAt: &end,
			Seen: s.seen.Load(), Added: s.added.Load(), Updated: s.updated.Load(),
			Removed: s.removed.Load(), Failed: s.failed.Load(),
		}
		if err != nil {
			st.Error = err.Error()
		}
		s.mu.Lock()
		s.status = st
		s.mu.Unlock()
		if err == nil {
			s.log.Info("library scan finished", "took", end.Sub(start).Round(time.Millisecond),
				"seen", st.Seen, "added", st.Added, "updated", st.Updated,
				"removed", st.Removed, "failed", st.Failed)
		}
	}()

	root, err := filepath.Abs(s.root)
	if err != nil {
		return err
	}
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		// Never treat a missing mount as an empty library.
		return fmt.Errorf("music folder %q is not available", root)
	}

	existing, err := s.loadKnown(ctx)
	if err != nil {
		return fmt.Errorf("load known files: %w", err)
	}
	var matchOnly []string
	if sub != "" {
		if fi, err := os.Stat(sub); err != nil || !fi.IsDir() {
			return fmt.Errorf("folder %q is not available", sub)
		}
		// Only what lies below the folder is of interest; the rest stays untouched.
		matchOnly = limitToFolder(existing, sub)
		root = sub
	}
	s.log.Info("library scan started", "root", root, "full", full, "known", len(existing))

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan fileInfo, s.workers*4)
	results := make(chan trackMeta, batchSize)

	covers := newCoverCache()
	var readers sync.WaitGroup
	for range s.workers {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for f := range jobs {
				m, err := readTrack(f, covers.get)
				if err != nil {
					s.failed.Add(1)
					s.log.Warn("cannot read file", "path", f.path, "err", err)
					continue
				}
				select {
				case results <- m:
				case <-ctx.Done():
					return
				}
			}
		}()
	}

	writeErr := make(chan error, 1)
	go func() {
		writeErr <- s.writeAll(ctx, results, cancel)
	}()

	seenPaths := make(map[string]struct{}, len(existing))
	// A track may take its cover from another audio file of the folder. When
	// that one is gone, the track has to be read again.
	missingCovers := map[string]bool{}
	lostCover := func(path, cover string) bool {
		if cover == "" || cover == path || !audioExts[strings.ToLower(filepath.Ext(cover))] {
			return false
		}
		lost, ok := missingCovers[cover]
		if !ok {
			_, err := os.Stat(cover)
			lost = errors.Is(err, fs.ErrNotExist)
			missingCovers[cover] = lost
		}
		return lost
	}
	unchanged := func(f fileInfo) bool {
		k, ok := existing[f.path]
		return ok && !full && k.size == f.size && k.mtimeUS == f.mtimeUS && !lostCover(f.path, k.cover)
	}
	send := func(f fileInfo) error {
		select {
		case jobs <- f:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	// Files with a known path that differs in case only wait for the end of the
	// walk: their rows may have to be respelled before they are written.
	index := foldIndex(existing)
	var held []fileInfo
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			s.log.Warn("cannot access path", "path", path, "err", err)
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && strings.HasPrefix(name, ".") {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || !audioExts[strings.ToLower(filepath.Ext(name))] {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		s.seen.Add(1)
		seenPaths[path] = struct{}{}
		f := fileInfo{path: path, size: info.Size(), mtimeUS: info.ModTime().UnixMicro()}
		if len(index) > 0 {
			if olds := index[foldKey(path)]; len(olds) > 1 || len(olds) == 1 && olds[0] != path {
				held = append(held, f)
				return nil
			}
		}
		if unchanged(f) {
			return nil
		}
		return send(f)
	})
	var respellErr error
	if walkErr == nil {
		var merged int64
		merged, respellErr = s.respell(ctx, existing, matchSpellings(index, seenPaths, held))
		s.removed.Add(merged)
		if respellErr == nil {
			for _, f := range held {
				if !unchanged(f) {
					if respellErr = send(f); respellErr != nil {
						break
					}
				}
			}
		}
	}
	close(jobs)
	readers.Wait()
	close(results)
	if err := <-writeErr; err != nil {
		return err
	}
	if walkErr != nil {
		return fmt.Errorf("walk library: %w", walkErr)
	}
	if respellErr != nil {
		return fmt.Errorf("respell paths: %w", respellErr)
	}
	for _, path := range matchOnly {
		delete(existing, path)
	}

	var gone []int64
	for path, k := range existing {
		if _, ok := seenPaths[path]; !ok {
			gone = append(gone, k.id)
		}
	}
	if len(gone) > 0 {
		tag, err := s.pool.Exec(ctx, `DELETE FROM tracks WHERE id = ANY($1)`, gone)
		if err != nil {
			return fmt.Errorf("remove missing files: %w", err)
		}
		s.removed.Add(tag.RowsAffected())
	}
	if s.added.Load()+s.updated.Load()+s.removed.Load() > 0 {
		if err := s.refreshAggregates(ctx); err != nil {
			return fmt.Errorf("refresh albums: %w", err)
		}
	}
	// Also without changes: names looked up meanwhile are applied.
	return artistnames.Reconcile(ctx, s.pool)
}

func (s *Scanner) loadKnown(ctx context.Context) (map[string]known, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, path, size, mtime_us, coalesce(cover_path, '') FROM tracks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]known)
	for rows.Next() {
		var k known
		var path string
		if err := rows.Scan(&k.id, &path, &k.size, &k.mtimeUS, &k.cover); err != nil {
			return nil, err
		}
		out[path] = k
	}
	return out, rows.Err()
}

// writeAll consumes read results and stores them in batched transactions.
// On error it cancels the scan and keeps draining so the readers can exit.
func (s *Scanner) writeAll(ctx context.Context, results <-chan trackMeta, cancel context.CancelFunc) error {
	w := &writer{artists: map[string]artistRef{}, albums: map[string]int64{}}
	batch := make([]trackMeta, 0, batchSize)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		added, updated, err := w.write(ctx, s.pool, batch)
		if err != nil {
			return err
		}
		s.added.Add(added)
		s.updated.Add(updated)
		batch = batch[:0]
		return nil
	}
	var err error
	for m := range results {
		if err != nil {
			continue // drain so readers can finish
		}
		batch = append(batch, m)
		if len(batch) == batchSize {
			if err = flush(); err != nil {
				cancel()
			}
		}
	}
	if err != nil {
		return err
	}
	return flush()
}

type writer struct {
	artists map[string]artistRef // by name_key
	albums  map[string]int64     // album_key -> id
}

// artistRef is the artist row of a name in the tags and the main artist it
// belongs to, mostly the same.
type artistRef struct {
	id, main int64
	tagged   bool // tag_mbids were written
}

// credited is the value of credited_artist_id.
func (a artistRef) credited() any {
	if a.id == a.main {
		return nil
	}
	return a.id
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullableInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

func (w *writer) artistID(ctx context.Context, tx pgx.Tx, name, sortTag, mbid string, mbids []string) (artistRef, error) {
	key := textnorm.Fold(name)
	if a, ok := w.artists[key]; ok {
		if !a.tagged && len(mbids) > 0 {
			if _, err := tx.Exec(ctx, `UPDATE artists SET tag_mbids = $2::uuid[] WHERE id = $1`, a.id, mbids); err != nil {
				return a, fmt.Errorf("update artist %q: %w", name, err)
			}
			a.tagged = true
			w.artists[key] = a
		}
		return a, nil
	}
	var a artistRef
	err := tx.QueryRow(ctx, `
		INSERT INTO artists (name, name_key, sort_key, search_key, mbid, mb_source, mb_status, tag_mbids)
		VALUES ($1, $2, $3, $2, $4::uuid,
		        CASE WHEN $4::uuid IS NULL THEN NULL ELSE 'tags' END,
		        CASE WHEN $4::uuid IS NULL THEN 'pending' ELSE 'matched' END, $5::uuid[])
		ON CONFLICT (name_key) DO UPDATE SET
		    -- An ID from the tags replaces one found by the matcher, never a manual one.
		    mbid = CASE WHEN artists.mb_source = 'manual' THEN artists.mbid
		                ELSE coalesce(excluded.mbid, artists.mbid) END,
		    mb_source = CASE WHEN artists.mb_source = 'manual' OR excluded.mbid IS NULL
		                     THEN artists.mb_source ELSE 'tags' END,
		    mb_status = CASE WHEN artists.mb_source = 'manual' OR excluded.mbid IS NULL
		                     THEN artists.mb_status ELSE 'matched' END,
		    tag_mbids = coalesce(excluded.tag_mbids, artists.tag_mbids)
		RETURNING id, coalesce(merged_into, id)`,
		name, key, textnorm.SortKey(name, sortTag), nullable(mbid), mbids).Scan(&a.id, &a.main)
	if err != nil {
		return a, fmt.Errorf("upsert artist %q: %w", name, err)
	}
	a.tagged = len(mbids) > 0
	w.artists[key] = a
	return a, nil
}

func albumKey(m trackMeta) string {
	if m.albumMBID != "" {
		return "mb:" + m.albumMBID
	}
	if m.album == unknownAlbum {
		// Don't merge every untagged folder into one album.
		return "dir:" + filepath.Dir(m.path)
	}
	return textnorm.Fold(m.albumArtist) + "\x1f" + textnorm.Fold(m.album)
}

func (w *writer) albumID(ctx context.Context, tx pgx.Tx, m trackMeta, artist artistRef) (int64, error) {
	key := albumKey(m)
	if id, ok := w.albums[key]; ok {
		return id, nil
	}
	var id int64
	err := tx.QueryRow(ctx, `
		INSERT INTO albums (title, artist_id, album_key, sort_key, search_key, year, genre,
		                    compilation, mbid, release_group_mbid, mb_source, title_key, credited_artist_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::uuid, $10::uuid,
		        CASE WHEN $9::uuid IS NULL THEN NULL ELSE 'tags' END, $11, $12)
		ON CONFLICT (album_key) DO UPDATE SET
		    title = excluded.title,
		    artist_id = excluded.artist_id,
		    credited_artist_id = excluded.credited_artist_id,
		    sort_key = excluded.sort_key,
		    search_key = excluded.search_key,
		    title_key = excluded.title_key,
		    year = coalesce(excluded.year, albums.year),
		    genre = coalesce(excluded.genre, albums.genre),
		    compilation = excluded.compilation,
		    -- IDs found by the matcher survive rescans (the album key doesn't
		    -- change); an ID from the tags replaces them, but never a manual one.
		    mbid = CASE WHEN albums.mb_source = 'manual' THEN albums.mbid
		                ELSE coalesce(excluded.mbid, albums.mbid) END,
		    release_group_mbid = CASE
		        WHEN albums.mb_source = 'manual' THEN albums.release_group_mbid
		        WHEN excluded.mbid IS NOT NULL AND excluded.mbid IS DISTINCT FROM albums.mbid
		            THEN excluded.release_group_mbid
		        ELSE coalesce(excluded.release_group_mbid, albums.release_group_mbid) END,
		    mb_source = CASE WHEN albums.mb_source = 'manual' OR excluded.mbid IS NULL
		                     THEN albums.mb_source ELSE 'tags' END,
		    mb_status = CASE WHEN albums.mb_source <> 'manual' AND excluded.mbid IS NOT NULL
		                          AND excluded.mbid IS DISTINCT FROM albums.mbid
		                     THEN 'pending' ELSE albums.mb_status END,
		    updated_at = now()
		RETURNING id`,
		m.album, artist.main, key, textnorm.SortKey(m.album, ""),
		textnorm.Fold(m.album+" "+m.albumArtist), m.year, nullable(m.genre),
		m.compilation, nullable(m.albumMBID), nullable(m.releaseGroupMBID),
		textnorm.Fold(m.album), artist.credited()).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("upsert album %q: %w", m.album, err)
	}
	w.albums[key] = id
	return id, nil
}

func (w *writer) write(ctx context.Context, pool *pgxpool.Pool, batch []trackMeta) (added, updated int64, err error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback(ctx)
	// Artist names aren't merged in the middle of a batch.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared($1, 0)`, db.ArtistNamesLockClass); err != nil {
		return 0, 0, err
	}

	// The caches may hold ids created in this transaction; drop them if it fails.
	committed := false
	defer func() {
		if !committed {
			clear(w.artists)
			clear(w.albums)
		}
	}()

	var b pgx.Batch
	for _, m := range batch {
		artist, err := w.artistID(ctx, tx, m.artist, m.artistSort, m.artistMBID, m.artistMBIDs)
		if err != nil {
			return 0, 0, err
		}
		albumArtist, err := w.artistID(ctx, tx, m.albumArtist, m.albumArtistSort, m.albumArtistMBID, m.albumArtistMBIDs)
		if err != nil {
			return 0, 0, err
		}
		albumID, err := w.albumID(ctx, tx, m, albumArtist)
		if err != nil {
			return 0, 0, err
		}
		b.Queue(`
			INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, disc_no, track_no,
			                    year, genre, duration_ms, format, codec, bitrate, sample_rate,
			                    bit_depth, channels, mbid, release_track_mbid, cover_path, search_key,
			                    mb_source, title_key, cover_small, credited_artist_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17,
			        $18::uuid, $19::uuid, $20, $21,
			        CASE WHEN $18::uuid IS NULL AND $19::uuid IS NULL THEN NULL ELSE 'tags' END, $22, $23, $24)
			ON CONFLICT (path) DO UPDATE SET
			    size = excluded.size, mtime_us = excluded.mtime_us, title = excluded.title,
			    album_id = excluded.album_id, artist_id = excluded.artist_id,
			    credited_artist_id = excluded.credited_artist_id,
			    disc_no = excluded.disc_no, track_no = excluded.track_no, year = excluded.year,
			    genre = excluded.genre, duration_ms = excluded.duration_ms,
			    format = excluded.format, codec = excluded.codec, bitrate = excluded.bitrate,
			    sample_rate = excluded.sample_rate, bit_depth = excluded.bit_depth,
			    channels = excluded.channels,
			    -- IDs found by the matcher stay while the file is still the same
			    -- song on the same album; IDs from the tags always win.
			    mbid = coalesce(excluded.mbid,
			        CASE WHEN tracks.album_id = excluded.album_id AND tracks.title = excluded.title
			             THEN tracks.mbid END),
			    release_track_mbid = coalesce(excluded.release_track_mbid,
			        CASE WHEN tracks.album_id = excluded.album_id AND tracks.title = excluded.title
			             THEN tracks.release_track_mbid END),
			    mb_source = CASE
			        WHEN excluded.mbid IS NOT NULL OR excluded.release_track_mbid IS NOT NULL THEN 'tags'
			        WHEN tracks.album_id = excluded.album_id AND tracks.title = excluded.title
			            THEN tracks.mb_source END,
			    cover_path = excluded.cover_path, cover_small = excluded.cover_small,
			    search_key = excluded.search_key, title_key = excluded.title_key,
			    updated_at = now()
			RETURNING (xmax = 0)`,
			m.path, m.size, m.mtimeUS, m.title, albumID, artist.main, m.discNo, m.trackNo,
			m.year, nullable(m.genre), m.durationMS, m.format, nullable(m.codec),
			nullableInt(m.bitrate), nullableInt(m.sampleRate), nullableInt(m.bitDepth),
			nullableInt(m.channels), nullable(m.mbid), nullable(m.releaseTrackMBID),
			nullable(m.coverPath), textnorm.Fold(m.title+" "+m.artist+" "+m.album),
			textnorm.Fold(m.title), m.coverSmall, artist.credited(),
		).QueryRow(func(row pgx.Row) error {
			var inserted bool
			if err := row.Scan(&inserted); err != nil {
				return err
			}
			if inserted {
				added++
			} else {
				updated++
			}
			return nil
		})
	}
	if err := tx.SendBatch(ctx, &b).Close(); err != nil {
		return 0, 0, fmt.Errorf("upsert tracks: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, err
	}
	committed = true
	return added, updated, nil
}

// refreshAggregates recomputes album totals, covers and lossless marks and removes
// albums and artists that no longer have any tracks.
func (s *Scanner) refreshAggregates(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	stmts := []string{
		`UPDATE albums a
		    SET track_count = s.n, duration_ms = s.d, cover_path = s.cover,
		        -- Another local cover in use: clients reload it, and retouch
		        -- proposals for the old one no longer apply.
		        art_rev = a.art_rev + (a.art_path IS NULL AND a.cover_path IS NOT NULL
		                               AND a.cover_path IS DISTINCT FROM s.cover)::int,
		        year = coalesce(a.year, s.year),
		        lossless = s.lossless
		   FROM (SELECT album_id,
		                count(*) AS n,
		                coalesce(sum(duration_ms), 0) AS d,
		                min(year) AS year,
		                bool_and(lossless) AS lossless,
		                -- Small folder images last, else images before embedded art.
		                (array_agg(cover_path ORDER BY
		                     cover_small,
		                     (cover_path ~* '\.(jpe?g|png|webp)$') DESC,
		                     disc_no NULLS LAST, track_no NULLS LAST, id)
		                 FILTER (WHERE cover_path IS NOT NULL))[1] AS cover
		           FROM tracks GROUP BY album_id) s
		  WHERE a.id = s.album_id
		    AND (a.track_count, a.duration_ms, a.cover_path, a.year, a.lossless)
		        IS DISTINCT FROM (s.n, s.d, s.cover, coalesce(a.year, s.year), s.lossless)`,
		`DELETE FROM albums a WHERE NOT EXISTS (SELECT 1 FROM tracks t WHERE t.album_id = a.id)`,
		`DELETE FROM artists ar
		  WHERE NOT EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ar.id)
		    AND NOT EXISTS (SELECT 1 FROM tracks t WHERE t.artist_id = ar.id)
		    -- Rows of another name of an artist stay while the tags name them.
		    AND NOT EXISTS (SELECT 1 FROM albums al WHERE al.credited_artist_id = ar.id)
		    AND NOT EXISTS (SELECT 1 FROM tracks t WHERE t.credited_artist_id = ar.id)`,
	}
	for _, q := range stmts {
		if _, err := tx.Exec(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// coverCache remembers the cover of each directory during a scan, so every
// directory is looked at once however many readers ask.
type coverCache struct {
	mu   sync.Mutex
	dirs map[string]func() folderCover
}

func newCoverCache() *coverCache { return &coverCache{dirs: map[string]func() folderCover{}} }

func (c *coverCache) get(dir string) folderCover {
	c.mu.Lock()
	resolve, ok := c.dirs[dir]
	if !ok {
		resolve = sync.OnceValue(func() folderCover { return findCover(dir) })
		c.dirs[dir] = resolve
	}
	c.mu.Unlock()
	return resolve()
}
