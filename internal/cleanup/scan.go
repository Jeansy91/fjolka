package cleanup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/lyrics"
)

const (
	batchSize = 200
	// namesBudget is how long the scan asks MusicBrainz for present artist
	// names; after it the cached names and the credited ones are used.
	namesBudget = 10 * time.Minute
	// yearsBudget is the same for the first release dates of the albums.
	yearsBudget = 10 * time.Minute
)

// item is a finding before it is stored.
type item struct {
	category string
	trackID  int64
	path     string
	detail   map[string]any
}

// StartScan starts a scan that builds a new plan (the old plan is dropped).
// It never changes a file. checkCover also looks at the covers, which reads
// the pictures of all files and takes longer.
func (s *Service) StartScan(ctx context.Context, checkCover bool) error {
	if err := s.writable(); err != nil {
		return err
	}
	if err := s.begin("scan"); err != nil {
		return err
	}
	var id int64
	tx, err := s.pool.Begin(ctx)
	if err == nil {
		defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
		if _, err = tx.Exec(ctx, `DELETE FROM cleanup_scans`); err == nil {
			// Keep the undo log of the last few runs.
			_, err = tx.Exec(ctx, `DELETE FROM cleanup_runs WHERE kind NOT IN ('auto', 'delete') AND id NOT IN (SELECT id FROM cleanup_runs WHERE kind NOT IN ('auto', 'delete') ORDER BY id DESC LIMIT 5)`)
		}
		if err == nil {
			// Removed singles and deleted albums stay until the trash is emptied,
			// restored singles for good.
			_, err = tx.Exec(ctx, `DELETE FROM cleanup_runs r WHERE (r.kind = 'auto' AND r.status IN ('done', 'failed') AND NOT r.summary ? 'restoring' OR r.kind = 'delete' AND r.status <> 'running')
				AND NOT EXISTS (SELECT 1 FROM cleanup_undo u WHERE u.run_id = r.id)`)
		}
		if err == nil {
			err = tx.QueryRow(ctx, `
				INSERT INTO cleanup_scans (status, check_cover, total) VALUES ('scanning', $1, (SELECT count(*) FROM tracks)) RETURNING id`, checkCover).Scan(&id)
		}
		if err == nil {
			err = tx.Commit(ctx)
		}
	}
	if err != nil {
		s.end()
		return err
	}
	s.launchScan(id)
	return nil
}

// Resume goes on with a paused scan.
func (s *Service) Resume(ctx context.Context) error {
	if err := s.writable(); err != nil {
		return err
	}
	if err := s.begin("scan"); err != nil {
		return err
	}
	var id int64
	err := s.pool.QueryRow(ctx, `UPDATE cleanup_scans SET status = 'scanning', error = '' WHERE status = 'paused' RETURNING id`).Scan(&id)
	if err != nil {
		s.end()
		return ErrNoScan
	}
	s.launchScan(id)
	return nil
}

// Pause stops a running scan; it can be resumed.
func (s *Service) Pause() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy == "scan" && s.cancel != nil {
		s.cancel()
	}
}

func (s *Service) launchScan(id int64) {
	ctx, cancel := context.WithCancel(s.baseCtx)
	s.mu.Lock()
	s.cancel = cancel
	s.mu.Unlock()
	go func() {
		defer s.end()
		defer cancel()
		err := s.runScan(ctx, id)
		fin := context.WithoutCancel(s.baseCtx)
		switch {
		case err == nil:
			_, _ = s.pool.Exec(fin, `UPDATE cleanup_scans SET status = 'ready', phase = 'done', finished_at = now() WHERE id = $1`, id)
			s.log.Info("library cleanup scan finished")
		case errors.Is(err, context.Canceled):
			_, _ = s.pool.Exec(fin, `UPDATE cleanup_scans SET status = 'paused' WHERE id = $1`, id)
		default:
			s.log.Error("library cleanup scan failed", "err", err)
			_, _ = s.pool.Exec(fin, `UPDATE cleanup_scans SET status = 'failed', error = $2 WHERE id = $1`, id, err.Error())
		}
	}()
}

type trackRow struct {
	id              int64
	path, title     string
	disc, track     int
	artist          string
	album           string
	albumArtist     string
	albumArtistMBID string
	year            int
	discs           int
	// originalDate is when the album first came out, "" when unknown.
	originalDate         string
	bitDepth, sampleRate int
	// editions is set when the library has another album of this artist with this title.
	editions bool
}

func (s *Service) runScan(ctx context.Context, id int64) error {
	var phase string
	var cursor int64
	var checkCover bool
	if err := s.pool.QueryRow(ctx, `SELECT phase, cursor, check_cover FROM cleanup_scans WHERE id = $1`, id).Scan(&phase, &cursor, &checkCover); err != nil {
		return err
	}
	cfg, err := s.cfg(ctx)
	if err != nil {
		return err
	}
	names := map[string]string{}
	switch phase {
	case "names":
		if err := s.namesPhase(ctx, id, names); err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, `UPDATE cleanup_scans SET phase = 'years', done = 0 WHERE id = $1`, id); err != nil {
			return err
		}
		phase = "years"
	case "years", "tracks":
		// A resumed scan reads the names from the cache again.
		if err := s.cachedNames(ctx, names); err != nil {
			return err
		}
	}
	if phase == "years" {
		if err := s.yearsPhase(ctx, id); err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, `UPDATE cleanup_scans SET phase = 'tracks', done = 0, total = (SELECT count(*) FROM tracks) WHERE id = $1`, id); err != nil {
			return err
		}
		phase = "tracks"
	}
	if phase == "tracks" {
		if err := s.tracksPhase(ctx, id, cursor, cfg, names); err != nil {
			return err
		}
		// A target that another item moves away is no conflict: the run
		// renames in the order that works.
		if _, err := s.pool.Exec(ctx, `
			UPDATE cleanup_items a SET detail = a.detail - 'conflict'
			 WHERE a.scan_id = $1 AND a.category = 'rename' AND a.detail ? 'conflict'
			   AND a.detail->>'other' IN (SELECT b.detail->>'from' FROM cleanup_items b WHERE b.scan_id = $1 AND b.category = 'rename' AND b.id <> a.id)`, id); err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, `UPDATE cleanup_scans SET phase = 'folders' WHERE id = $1`, id); err != nil {
			return err
		}
	}
	if err := s.singlesPhase(ctx, id); err != nil {
		return err
	}
	return s.foldersPhase(ctx, id, cfg, checkCover)
}

// namesPhase fetches the present names of the album artists, so the folder part
// of the template can follow a renamed artist.
func (s *Service) namesPhase(ctx context.Context, id int64, names map[string]string) error {
	if s.artistName == nil {
		return nil
	}
	mbids, err := s.artistIDs(ctx)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE cleanup_scans SET total = $2, done = 0 WHERE id = $1`, id, len(mbids)); err != nil {
		return err
	}
	deadline := s.now().Add(namesBudget)
	for i, m := range mbids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if n, ok := s.artistName(ctx, m, s.now().After(deadline)); ok && n != "" {
			names[m] = n
		}
		if i%20 == 19 {
			_, _ = s.pool.Exec(ctx, `UPDATE cleanup_scans SET done = $2 WHERE id = $1`, id, i+1)
		}
	}
	return nil
}

// cachedNames fills names without asking MusicBrainz.
func (s *Service) cachedNames(ctx context.Context, names map[string]string) error {
	if s.artistName == nil {
		return nil
	}
	mbids, err := s.artistIDs(ctx)
	if err != nil {
		return err
	}
	for _, m := range mbids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if n, ok := s.artistName(ctx, m, true); ok && n != "" {
			names[m] = n
		}
	}
	return nil
}

func (s *Service) artistIDs(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT ar.mbid::text FROM albums al JOIN artists ar ON ar.id = al.artist_id WHERE ar.mbid IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

type albumRow struct {
	ID           int64
	ReleaseGroup string
	Path         string
}

// yearsPhase finds out when each album first came out and stores it, so all
// tracks of an album agree, also after a resume. It starts over when it was
// interrupted; what MusicBrainz answered is cached.
func (s *Service) yearsPhase(ctx context.Context, id int64) error {
	if _, err := s.pool.Exec(ctx, `UPDATE cleanup_scans SET total = (SELECT count(*) FROM albums), done = 0 WHERE id = $1`, id); err != nil {
		return err
	}
	deadline := s.now().Add(yearsBudget)
	var cursor int64
	done := 0
	for {
		// The path is that of the album's first track.
		rows, err := s.pool.Query(ctx, `
			SELECT al.id, coalesce(al.release_group_mbid::text, ''),
			       coalesce((SELECT t.path FROM tracks t WHERE t.album_id = al.id ORDER BY t.id LIMIT 1), '')
			  FROM albums al WHERE al.id > $1 ORDER BY al.id LIMIT $2`, cursor, batchSize)
		if err != nil {
			return err
		}
		batch, err := pgx.CollectRows(rows, pgx.RowToStructByPos[albumRow])
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		for _, al := range batch {
			date := s.originalDate(ctx, al, s.now().After(deadline))
			// An interrupted lookup says nothing.
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if _, err := s.pool.Exec(ctx, `UPDATE albums SET original_date = $2 WHERE id = $1`, al.ID, date); err != nil {
				return err
			}
			if done++; done%20 == 0 {
				_, _ = s.pool.Exec(ctx, `UPDATE cleanup_scans SET done = $2 WHERE id = $1`, id, done)
			}
			if s.pause > 0 {
				time.Sleep(s.pause)
			}
		}
		cursor = batch[len(batch)-1].ID
	}
}

// originalDate takes the first release date of an album from the catalog
// cache, else from the tags of its first file, else from MusicBrainz.
func (s *Service) originalDate(ctx context.Context, al albumRow, cachedOnly bool) string {
	ask := func(cachedOnly bool) string {
		if s.origDate == nil || al.ReleaseGroup == "" {
			return ""
		}
		d, ok := s.origDate(ctx, al.ReleaseGroup, cachedOnly)
		if !ok {
			return ""
		}
		return importer.NormalizeDate(d)
	}
	if d := ask(true); d != "" {
		return d
	}
	p := filepath.Clean(al.Path)
	if filepath.IsAbs(p) && importer.Under(s.root, p) && p != s.root {
		if _, err := s.regularFile(p); err == nil {
			if tags, err := taglib.ReadTags(p); err == nil {
				if d := importer.OriginalDateOf(tags); d != "" {
					return d
				}
			}
		}
	}
	if cachedOnly {
		return ""
	}
	return ask(false)
}

const trackQuery = `
	SELECT t.id, t.path, t.title, coalesce(t.disc_no, 0), coalesce(t.track_no, 0), ta.name, al.title, aa.name, coalesce(aa.mbid::text, ''), coalesce(al.year, 0),
	       coalesce((SELECT max(x.disc_no) FROM tracks x WHERE x.album_id = t.album_id), 1),
	       al.original_date, coalesce(t.bit_depth, 0), coalesce(t.sample_rate, 0),
	       EXISTS (SELECT 1 FROM albums o WHERE o.artist_id = al.artist_id AND o.id <> al.id AND lower(o.title) = lower(al.title)
	                  AND coalesce(o.credited_artist_id, o.artist_id) = aa.id)
	  FROM tracks t JOIN albums al ON al.id = t.album_id
	  -- The names the tags carry, also where the artist is merged into another.
	  JOIN artists aa ON aa.id = coalesce(al.credited_artist_id, al.artist_id)
	  JOIN artists ta ON ta.id = coalesce(t.credited_artist_id, t.artist_id)
	 WHERE t.id > $1 ORDER BY t.id LIMIT $2`

func (s *Service) tracksPhase(ctx context.Context, scanID, cursor int64, cfg Config, names map[string]string) error {
	for {
		rows, err := s.pool.Query(ctx, trackQuery, cursor, batchSize)
		if err != nil {
			return err
		}
		var batch []trackRow
		for rows.Next() {
			var r trackRow
			if err := rows.Scan(&r.id, &r.path, &r.title, &r.disc, &r.track, &r.artist, &r.album, &r.albumArtist, &r.albumArtistMBID, &r.year, &r.discs,
				&r.originalDate, &r.bitDepth, &r.sampleRate, &r.editions); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		found, skipped := s.inspectAll(ctx, batch, cfg, names)
		if ctx.Err() != nil {
			return ctx.Err() // the batch is looked at again when resumed
		}
		last := batch[len(batch)-1].id
		if err := s.store(ctx, scanID, found, last, len(batch), skipped); err != nil {
			return err
		}
		cursor = last
	}
}

// inspectAll judges the tracks of a batch, several at a time, and returns what
// was found in the order of the batch. names is only read. It stops early when
// ctx is cancelled; the result is incomplete then.
func (s *Service) inspectAll(ctx context.Context, batch []trackRow, cfg Config, names map[string]string) (found []item, skipped int) {
	results := make([][]item, len(batch))
	judged := make([]bool, len(batch))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range max(s.workers, 1) {
		wg.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= len(batch) {
					return
				}
				results[i], judged[i] = s.inspect(batch[i], cfg, names)
				if s.pause > 0 {
					time.Sleep(s.pause)
				}
			}
		})
	}
	wg.Wait()
	for i := range batch {
		if !judged[i] {
			skipped++
		}
		found = append(found, results[i]...)
	}
	return found, skipped
}

// store writes the findings of a batch and moves the cursor in one transaction,
// so a resumed scan never repeats or loses a batch.
func (s *Service) store(ctx context.Context, scanID int64, found []item, cursor int64, n, skipped int) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	for _, it := range found {
		detail, _ := json.Marshal(it.detail)
		var tid *int64
		if it.trackID > 0 {
			tid = &it.trackID
		}
		if _, err := tx.Exec(ctx, `INSERT INTO cleanup_items (scan_id, category, track_id, path, detail) VALUES ($1, $2, $3, $4, $5)`,
			scanID, it.category, tid, it.path, detail); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE cleanup_scans SET cursor = CASE WHEN $2 > 0 THEN $2 ELSE cursor END, done = done + $3, skipped = skipped + $4 WHERE id = $1`, scanID, cursor, n, skipped); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// inspect judges one track. ok is false when the file can't be judged.
func (s *Service) inspect(r trackRow, cfg Config, names map[string]string) (out []item, ok bool) {
	p := filepath.Clean(r.path)
	if !filepath.IsAbs(p) || !importer.Under(s.root, p) || p == s.root {
		return nil, false
	}
	if _, err := s.regularFile(p); err != nil {
		return nil, false
	}
	rel := s.relOf(p)
	tags, err := taglib.ReadTags(p)
	if err != nil {
		return nil, false
	}

	// Name.
	if cfg.Template != nil {
		cur := names[r.albumArtistMBID]
		if cur == "" {
			cur = r.albumArtist
		}
		d := importer.Data{
			AlbumArtist: r.albumArtist, AlbumArtistCurrent: cur, Artist: r.artist, Album: r.album, Year: r.year, Title: r.title,
			Track: r.track, Disc: r.disc, Discs: max(r.discs, 1), Ext: strings.TrimPrefix(filepath.Ext(p), "."),
			OriginalYear: importer.YearOf(r.originalDate), BitDepth: r.bitDepth, SampleRate: r.sampleRate,
		}
		// Two editions of one album must not be merged into one folder.
		if r.editions {
			d.OriginalYear = r.year
		}
		if plan, err := importer.PlanRename(cfg.Template, s.root, p, d); err == nil && plan.To != p {
			det := map[string]any{"from": rel, "to": plan.Rel}
			// Another spelling of the file's own name is no conflict.
			if other, kind := s.counterpart(p, plan.To); other != "" {
				det["conflict"], det["other"] = kind, s.relOf(other)
			}
			out = append(out, item{CatRename, r.id, rel, det})
		}
	}

	// Missing tags that are known.
	if ch := importer.PlanFill(tags, r.originalDate); len(ch.Changed) > 0 {
		out = append(out, item{CatFill, r.id, rel, map[string]any{"added": addedList(addedTags(tags, ch))}})
	}

	// Junk tags.
	if ch := importer.PlanCleanup(tags, cfg.Policy); len(ch.Removed) > 0 {
		list := make([]map[string]any, 0, len(ch.Removed))
		for _, k := range ch.Removed {
			list = append(list, tagSample(k, tags))
		}
		det := map[string]any{"removed": list}
		if added := addedTags(tags, ch); len(added) > 0 {
			det["added"] = addedList(added)
		}
		out = append(out, item{CatTags, r.id, rel, det})
	}

	// Tag containers. What ordinary players read past is left alone.
	if rep, err := importer.InspectTagsOf(p, tags); err == nil && rep.NeedsCleaning() {
		probs := make([]map[string]string, 0, len(rep.Problems))
		for _, pr := range rep.Problems {
			probs = append(probs, map[string]string{"code": pr.Code, "detail": pr.Detail})
		}
		out = append(out, item{CatContainers, r.id, rel, map[string]any{"problems": probs, "format": rep.Format}})
	}

	// Lyrics in the tags without a .lrc file.
	if !importer.HasLyricsFile(p) {
		if text, found := lyrics.EmbeddedLRC(tags); found {
			_, synced := lyrics.Parse(text)
			out = append(out, item{CatLyrics, r.id, rel, map[string]any{"synced": synced, "chars": utf8.RuneCountInString(text), "preview": preview(text)}})
		}
	}
	return out, true
}

// addedTags are the tags of a change that the file doesn't have yet.
func addedTags(tags map[string][]string, c importer.TagChange) map[string][]string {
	out := map[string][]string{}
	for _, k := range c.Changed {
		if valuesOf(tags, k) == nil {
			out[k] = c.Result[k]
		}
	}
	return out
}

// addedList is addedTags for the preview, sorted by name.
func addedList(added map[string][]string) []map[string]any {
	list := make([]map[string]any, 0, len(added))
	for _, k := range slices.Sorted(maps.Keys(added)) {
		list = append(list, map[string]any{"key": k, "value": preview(strings.Join(added[k], ", "))})
	}
	return list
}

// tagSample describes a tag for the preview: its name (as in the file) and
// a shortened first value.
func tagSample(key string, tags map[string][]string) map[string]any {
	for k, v := range tags {
		if strings.EqualFold(k, key) {
			sample := ""
			if len(v) > 0 {
				sample = preview(v[0])
			}
			return map[string]any{"key": k, "value": sample, "count": len(v)}
		}
	}
	return map[string]any{"key": key, "value": "", "count": 0}
}

func preview(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > 80 {
		r := []rune(s)
		s = string(r[:80]) + "…"
	}
	return s
}

var txtLooksLikeLyrics = regexp.MustCompile(`^\d{1,3}([-.]\d{1,3})?([ ._-]|$)`)

// foldersPhase walks the library for orphaned lyrics files, empty folders
// and, when asked, missing covers.
func (s *Service) foldersPhase(ctx context.Context, scanID int64, cfg Config, checkCover bool) error {
	// This phase starts over when it was interrupted.
	if _, err := s.pool.Exec(ctx, `DELETE FROM cleanup_items WHERE scan_id = $1 AND category IN ('orphans', 'folders', 'cover')`, scanID); err != nil {
		return err
	}
	seen := 0
	var pending []item
	flush := func() error {
		if len(pending) == 0 && seen == 0 {
			return nil
		}
		err := s.store(ctx, scanID, pending, 0, 0, 0)
		if err == nil {
			_, err = s.pool.Exec(ctx, `UPDATE cleanup_scans SET folders_seen = $2 WHERE id = $1`, scanID, seen)
		}
		pending = nil
		return err
	}
	// emptyTree reports whether dir holds nothing but empty folders (and records them).
	var walk func(dir string) (empty bool, err error)
	walk = func(dir string) (bool, error) {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return false, nil //nolint:nilerr // an unreadable folder is left alone
		}
		seen++
		if seen%50 == 0 {
			if err := flush(); err != nil {
				return false, err
			}
			if s.pause > 0 {
				time.Sleep(s.pause)
			}
		}
		audio := map[string]bool{}
		var audioFiles []string
		for _, e := range entries {
			if e.Type().IsRegular() && !strings.HasPrefix(e.Name(), ".") && importer.IsAudio(e.Name()) {
				audio[strings.ToLower(strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())))] = true
				audioFiles = append(audioFiles, filepath.Join(dir, e.Name()))
			}
		}
		emptyKids, kids := 0, 0
		other := 0
		for _, e := range entries {
			name := e.Name()
			full := filepath.Join(dir, name)
			switch {
			case e.IsDir():
				kids++
				if strings.HasPrefix(name, ".") {
					other++ // hidden folders (trash, backups) are never looked into or removed
					continue
				}
				empty, err := walk(full)
				if err != nil {
					return false, err
				}
				if empty {
					emptyKids++
				}
			case e.Type().IsRegular():
				other++
				ext := strings.ToLower(filepath.Ext(name))
				stem := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
				if strings.HasPrefix(name, ".") || audio[stem] {
					continue
				}
				if ext == ".lrc" || (ext == ".txt" && txtLooksLikeLyrics.MatchString(stem) && len(audioFiles) > 0) {
					det := map[string]any{"kind": strings.TrimPrefix(ext, ".")}
					if fi, err := e.Info(); err == nil {
						det["size"] = fi.Size()
					}
					pending = append(pending, item{CatOrphans, 0, s.relOf(full), det})
				}
			default:
				other++
			}
		}
		if dir != s.root && other == 0 && kids == emptyKids {
			pending = append(pending, item{CatFolders, 0, s.relOf(dir), map[string]any{"children": emptyKids}})
			return true, nil
		}
		if checkCover && len(audioFiles) > 0 {
			if it, ok := s.coverFinding(dir, audioFiles, cfg.Cover); ok {
				pending = append(pending, it)
			}
		}
		return false, nil
	}
	if _, err := walk(s.root); err != nil {
		return err
	}
	return flush()
}

// coverFinding says whether the cover of an album folder lacks what the cover
// setting wants, and where a cover could come from.
func (s *Service) coverFinding(dir string, audio []string, mode string) (item, bool) {
	slices.Sort(audio)
	wantFolder := mode == importer.CoverFolder || mode == importer.CoverBoth
	wantEmbed := mode == importer.CoverEmbedded || mode == importer.CoverBoth
	hasFolder := importer.HasCoverFile(dir)
	var withPic, without []string
	for _, a := range audio {
		if img, err := taglib.ReadImage(a); err == nil && len(img) > 0 {
			withPic = append(withPic, a)
		} else {
			without = append(without, a)
		}
	}
	if !hasFolder && len(withPic) == 0 {
		return item{}, false // no cover anywhere: nothing to copy from
	}
	det := map[string]any{"mode": mode}
	if wantFolder && !hasFolder {
		det["folder"] = true
	}
	if wantEmbed && len(without) > 0 {
		det["embed"] = len(without)
	}
	if det["folder"] == nil && det["embed"] == nil {
		return item{}, false
	}
	if !hasFolder {
		det["source"] = s.relOf(withPic[0])
	} else {
		det["source"] = "folder"
	}
	det["files"] = len(audio)
	return item{CatCover, 0, s.relOf(dir), det}, true
}

// asError wraps a message for an item that failed.
func asError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errInUse):
		return errInUse.Error()
	case errors.Is(err, os.ErrExist):
		return "exists"
	case errors.Is(err, fs.ErrNotExist):
		return "missing"
	case errors.Is(err, errOutside):
		return "outside"
	case errors.Is(err, importer.ErrNotRegular):
		return "not_regular"
	}
	return fmt.Sprint(err)
}
