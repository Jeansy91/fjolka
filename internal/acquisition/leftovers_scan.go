package acquisition

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/downloadclient"
	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/metadata"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/release"
)

// ---- files in use ------------------------------------------------------------

// leftoverUse is what belongs to downloads and must not be touched.
type leftoverUse struct {
	// paths are files and folders of downloads, resolved.
	paths []string
	// names are job and torrent names whose place isn't known.
	names map[string]bool
	// shared are folders many downloads share (save paths, mapped folders).
	shared map[string]bool
	// down are the clients that didn't answer; torrents is set when one of
	// them is a torrent client, whose seeding files are then unknown.
	down     []string
	torrents bool
}

// uses reports whether an item touches something in use.
func (u *leftoverUse) uses(root, dir string, files []string) bool {
	for _, p := range u.paths {
		// A download inside the item's own folder.
		if dir != root && !u.shared[dir] && importer.Under(dir, p) {
			return true
		}
	}
	for _, f := range files {
		if u.file(root, f) {
			return true
		}
	}
	return false
}

// file reports whether one file belongs to a download.
func (u *leftoverUse) file(root, f string) bool {
	for _, p := range u.paths {
		if importer.Under(p, f) {
			return true
		}
	}
	rel := relSlash(root, f)
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		if i == len(parts)-1 {
			if u.names[folderKey(part)] {
				return true
			}
			part = strings.TrimSuffix(part, filepath.Ext(part))
		}
		if k := folderKey(part); k != "" && u.names[k] {
			return true
		}
	}
	return false
}

// inUse asks the download table and the clients what belongs to downloads.
func (s *Service) inUse(ctx context.Context) (*leftoverUse, error) {
	u := &leftoverUse{names: map[string]bool{}, shared: map[string]bool{}, down: []string{}}
	addName := func(n string) {
		if k := folderKey(n); k != "" {
			u.names[k] = true
		}
	}
	addPath := func(p string) bool {
		if p == "" || !filepath.IsAbs(p) {
			return false
		}
		r, err := resolvePath(p)
		if err != nil {
			return false
		}
		u.paths = append(u.paths, r)
		_, err = within(s.downloadsDirs, r)
		return err == nil
	}

	rows, err := s.pool.Query(ctx, `
		SELECT client_id, client_path, title FROM downloads
		 WHERE status IN ('queued', 'downloading', 'completed', 'importing', 'import_blocked', 'set_aside')`)
	if err != nil {
		return nil, err
	}
	jobs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (importJob, error) {
		var j importJob
		err := row.Scan(&j.ClientID, &j.ClientPath, &j.Title)
		return j, err
	})
	if err != nil {
		return nil, err
	}
	for _, j := range jobs {
		if j.ClientPath == "" {
			addName(strings.TrimSuffix(strings.TrimSpace(j.Title), ".nzb"))
			continue
		}
		p, _ := s.localSource(ctx, j)
		addPath(p)
	}

	clients, err := s.clientRows(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, c := range clients {
		mapped := func(p string) string {
			if c.RemotePath != "" && p != "" {
				if m, ok := importer.MapPath(c.RemotePath, c.LocalPath, p); ok {
					return m
				}
			}
			return p
		}
		for _, d := range []string{mapped(c.SavePath), c.LocalPath} {
			if r, err := resolvePath(d); d != "" && err == nil {
				u.shared[r] = true
			}
		}
		if !c.Enabled {
			continue
		}
		cl, err := s.connect(c)
		var list []downloadclient.Item
		if err == nil {
			list, err = cl.List(ctx, downloadclient.Query{})
		}
		if errors.Is(err, downloadclient.ErrAddOnly) {
			continue // the downloads table knows Fjolka's own jobs
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			u.down = append(u.down, c.Name)
			u.torrents = u.torrents || downloadclient.Protocol(c.Kind) == "torrent"
			continue
		}
		for _, it := range list {
			if c.Kind == downloadclient.KindSABnzbd {
				if it.State != downloadclient.Completed && it.State != downloadclient.Failed {
					addName(it.Name)
					addPath(mapped(it.Path))
				}
				continue
			}
			// Every torrent, seeding ones too. One whose folder is not below the
			// downloads folders (a missing path mapping?) counts by its name.
			p := mapped(it.Path)
			if !addPath(p) {
				addName(it.Name)
				if p != "" {
					addName(filepath.Base(p))
				}
			}
		}
	}
	return u, nil
}

// batchUse is inUse, asked once for a batch of imports.
func (s *Service) batchUse(ctx context.Context) (*leftoverUse, error) {
	l := &s.leftovers
	l.useMu.Lock()
	defer l.useMu.Unlock()
	if l.use != nil && time.Since(l.useAt) < 30*time.Second {
		return l.use, nil
	}
	u, err := s.inUse(ctx)
	if err != nil {
		return nil, err
	}
	l.use, l.useAt = u, time.Now()
	return u, nil
}

func (s *Service) forgetUse() {
	s.leftovers.useMu.Lock()
	s.leftovers.use = nil
	s.leftovers.useMu.Unlock()
}

// ---- the scan ----------------------------------------------------------------

// StartLeftoverScan starts a scan, or goes on with a stopped one: items that
// didn't change keep their match. It runs until it is done, stopped or base ends.
func (s *Service) StartLeftoverScan(ctx, base context.Context) error {
	if !s.online || s.mb == nil {
		return ErrLeftoverOffline
	}
	if len(s.downloadsDirs) == 0 {
		return ErrLeftoverNoDir
	}
	if len(s.leftoverRoots()) == 0 {
		return ErrLeftoverNoDownloads
	}
	l := &s.leftovers
	l.scanMu.Lock()
	defer l.scanMu.Unlock()
	if l.done != nil {
		select {
		case <-l.done:
		default:
			return ErrLeftoverBusy
		}
	}
	var seq int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO leftover_scan (id, seq, status, started_at) VALUES (1, 1, 'running', $1)
		ON CONFLICT (id) DO UPDATE SET seq = leftover_scan.seq + 1, status = 'running', phase = 'files', done = 0, total = 0, busy = 0, bad_names = 0,
		       error = '', clients_down = '{}', started_at = $1, finished_at = NULL
		RETURNING seq`, s.now()).Scan(&seq)
	if err != nil {
		return err
	}
	sctx, cancel := context.WithCancel(base)
	done := make(chan struct{})
	l.cancel, l.done = cancel, done
	go func() {
		defer close(done)
		defer cancel()
		s.runLeftoverScan(sctx, seq)
	}()
	return nil
}

// StopLeftoverScan stops a running scan and waits until it has stopped.
func (s *Service) StopLeftoverScan() {
	l := &s.leftovers
	l.scanMu.Lock()
	cancel, done := l.cancel, l.done
	l.scanMu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (s *Service) runLeftoverScan(ctx context.Context, seq int64) {
	status, code := "done", ""
	defer func() {
		if p := recover(); p != nil {
			s.log.Error("leftover scan crashed", "panic", p)
			status, code = "failed", "scan_failed"
		}
		if ctx.Err() != nil {
			status, code = "paused", ""
		}
		_, err := s.pool.Exec(context.WithoutCancel(ctx), `UPDATE leftover_scan SET status = $2, error = $3, finished_at = $4 WHERE id = 1 AND seq = $1`,
			seq, status, code, s.now())
		if err != nil {
			s.log.Warn("record leftover scan", "err", err)
		}
	}()
	err := s.scanLeftoverFiles(ctx, seq)
	if err == nil {
		err = s.matchLeftovers(ctx, seq)
	}
	switch {
	case errors.Is(err, errMusicBrainzAway):
		status, code = "paused", ErrMusicBrainzDown
	case err != nil && ctx.Err() == nil:
		s.log.Warn("leftover scan failed", "err", err)
		status, code = "failed", "scan_failed"
	}
}

func (s *Service) scanProgress(ctx context.Context, seq int64, phase string, done, total int) error {
	_, err := s.pool.Exec(ctx, `UPDATE leftover_scan SET phase = $2, done = $3, total = $4 WHERE id = 1 AND seq = $1`, seq, phase, done, total)
	return err
}

// scanLeftoverFiles groups the files of all downloads folders and updates the items.
func (s *Service) scanLeftoverFiles(ctx context.Context, seq int64) error {
	use, err := s.inUse(ctx)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE leftover_scan SET clients_down = $2 WHERE id = 1 AND seq = $1`, seq, use.down); err != nil {
		return err
	}
	roots := s.leftoverRoots()
	lib := s.resolvedLibrary()
	var groups []importer.Group
	var walked []string
	badNames := 0
	for _, root := range roots {
		skip := []string{lib}
		for _, other := range roots {
			if other != root && importer.Under(root, other) {
				skip = append(skip, other) // walked on its own
			}
		}
		g, err := importer.FindGroups(ctx, root, importer.GroupOptions{
			Skip: skip, Now: s.now(), Quiet: orDefault(s.leftovers.quiet, leftoverQuiet),
			BadName: func(string) { badNames++ },
		})
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.log.Warn("could not read a downloads folder", "root", root, "err", err)
			continue
		}
		walked = append(walked, root)
		groups = append(groups, g...)
	}
	if err := s.scanProgress(ctx, seq, "files", 0, len(groups)); err != nil {
		return err
	}
	busy := 0
	for i, g := range groups {
		if err := ctx.Err(); err != nil {
			return err
		}
		if g.Busy {
			busy++
			// Not listed, but what an admin ignored stays ignored.
			if _, err := s.pool.Exec(ctx, `UPDATE leftover_items SET seen_scan = $2 WHERE item_key = $1 AND status = 'ignored'`, itemKey(g), seq); err != nil {
				return err
			}
		} else if err := s.upsertLeftover(ctx, seq, g, use); err != nil {
			return err
		}
		if err := s.scanProgress(ctx, seq, "files", i+1, len(groups)); err != nil {
			return err
		}
	}
	// What is not there any more; rows of a folder that couldn't be read (or is
	// not mounted) stay.
	var configured []string
	for _, d := range s.downloadsDirs {
		if r, err := resolvePath(d); err == nil {
			configured = append(configured, r)
		}
	}
	if _, err := s.pool.Exec(ctx, `
		DELETE FROM leftover_items WHERE status IN ('new', 'open', 'ignored') AND seen_scan < $1 AND (root = ANY($2) OR NOT root = ANY($3))`,
		seq, walked, configured); err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE leftover_scan SET busy = $2, bad_names = $3 WHERE id = 1 AND seq = $1`, seq, busy, badNames)
	return err
}

func itemKey(g importer.Group) string { return g.Root + "\x1f" + g.Dir + "\x1f" + g.Key }

// bestFormat is the best quality of one of the files, "" when one of them
// has a format without a place in the quality order.
func bestFormat(files []importer.File) string {
	best := ""
	for _, f := range files {
		format := sourceFormat([]importer.File{f})
		if format == "" {
			return ""
		}
		if release.Better(format, best) {
			best = format
		}
	}
	return best
}

// statFiles records size and time of the files of an item.
func statFiles(root string, paths []string) ([]leftoverFile, bool) {
	out := make([]leftoverFile, len(paths))
	for i, p := range paths {
		fi, err := os.Lstat(p)
		if err != nil || !fi.Mode().IsRegular() {
			return nil, false
		}
		out[i] = leftoverFile{Path: relSlash(root, p), Size: fi.Size(), MTime: fi.ModTime().UnixNano()}
	}
	return out, true
}

func signature(files []leftoverFile) string {
	lines := make([]string, len(files))
	for i, f := range files {
		lines[i] = fmt.Sprintf("%s\x00%d\x00%d\n", f.Path, f.Size, f.MTime)
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "")))
	return hex.EncodeToString(sum[:])
}

func (s *Service) upsertLeftover(ctx context.Context, seq int64, g importer.Group, use *leftoverUse) error {
	s.leftovers.mu.Lock()
	defer s.leftovers.mu.Unlock()
	files, ok := statFiles(g.Root, g.Files)
	if !ok {
		return nil // moved away meanwhile
	}
	sig := signature(files)
	key := itemKey(g)
	old, err := scanLeftover(s.pool.QueryRow(ctx, `SELECT `+leftoverCols+` FROM leftover_items WHERE item_key = $1 AND status NOT IN ('imported', 'trashed')`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		old, err = nil, nil
	}
	if err != nil {
		return err
	}
	if old != nil && (old.Status == LeftoverQueued || old.Status == LeftoverImporting) {
		_, err := s.pool.Exec(ctx, `UPDATE leftover_items SET seen_scan = $2 WHERE id = $1`, old.ID, seq)
		return err
	}
	used := use.uses(g.Root, g.Dir, g.Files)
	var id int64
	if old == nil || old.Sig != sig {
		src, err := importer.ScanFiles(g.Dir, g.Files)
		if err != nil {
			return nil // gone meanwhile
		}
		var size, ms int64
		for _, f := range files {
			size += f.Size
		}
		for _, f := range src.Files {
			ms += int64(f.DurationMS)
		}
		raw, err := json.Marshal(files)
		if err != nil {
			return err
		}
		verdict, status := "", LeftoverNew
		if used {
			verdict, status = VerdictInUse, LeftoverOpen
		}
		args := []any{key, g.Root, g.Dir, raw, sig, len(files), size, ms, sourceFormat(src.Files), len(src.Unreadable),
			g.Artist, g.Album, g.Year, status, verdict, seq, s.now(), bestFormat(src.Files)}
		if old == nil {
			_, err = s.pool.Exec(ctx, `
				INSERT INTO leftover_items (item_key, root, dir, files, sig, file_count, size, duration_ms, format, unreadable, artist, album, year,
				       status, verdict, seen_scan, created_at, updated_at, best_format)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $17, $18)`, args...)
			return err
		}
		_, err = s.pool.Exec(ctx, `
			UPDATE leftover_items SET root = $2, dir = $3, files = $4, sig = $5, file_count = $6, size = $7, duration_ms = $8, format = $9,
			       unreadable = $10, artist = $11, album = $12, year = $13, status = $14, verdict = $15, seen_scan = $16, updated_at = $17, best_format = $18,
			       looked_up = false, release_group_mbid = NULL, release_mbid = NULL, match_artist = '', match_album = '', match_date = '',
			       auto = false, pairs = 0, quality = 0, report = NULL, library_album_id = NULL, library_tracks = 0, library_format = '',
			       error = '', error_detail = '', import_dir = '', summary = NULL, retry_at = NULL
			 WHERE item_key = $1 AND status IN ('new', 'open', 'ignored')`, args...)
		return err
	}
	id = old.ID
	status, errCode := old.Status, ""
	if old.Error == errInterrupted {
		errCode = errInterrupted
	}
	switch {
	case used:
		old.Verdict = VerdictInUse
		if status != LeftoverIgnored {
			status = LeftoverOpen
		}
	case !old.LookedUp:
		old.Verdict = ""
		if status != LeftoverIgnored {
			status = LeftoverNew
		}
	default:
		c, err := s.classify(ctx, old)
		if err != nil {
			return err
		}
		old.apply(c)
		if status != LeftoverIgnored {
			status = LeftoverOpen
		}
	}
	if err := s.saveClass(ctx, old); err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE leftover_items SET status = $2, error = $3, error_detail = '', seen_scan = $4 WHERE id = $1`, id, status, errCode, seq)
	return err
}

// ---- matching ----------------------------------------------------------------

var errMusicBrainzAway = errors.New("musicbrainz is not answering")

// matchLeftovers looks up the new items at MusicBrainz, one after the other.
func (s *Service) matchLeftovers(ctx context.Context, seq int64) error {
	rows, err := s.pool.Query(ctx, `SELECT id FROM leftover_items WHERE status = 'new' AND seen_scan = $1 ORDER BY lower(artist), lower(album), id`, seq)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	if err := s.scanProgress(ctx, seq, "match", 0, len(ids)); err != nil {
		return err
	}
	failures := 0
	for i := 0; i < len(ids); i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := s.matchNew(ctx, ids[i])
		if errors.Is(err, errMusicBrainzAway) {
			if failures++; failures >= 3 {
				return errMusicBrainzAway
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(orDefault(s.leftovers.retry, leftoverRetry)):
			}
			i--
			continue
		}
		if err != nil {
			return err
		}
		failures = 0
		if err := s.scanProgress(ctx, seq, "match", i+1, len(ids)); err != nil {
			return err
		}
	}
	return nil
}

// matchNew looks one new item up. MusicBrainz is asked without the lock.
func (s *Service) matchNew(ctx context.Context, id int64) error {
	r, err := s.leftover(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if r.Status != LeftoverNew || !unchanged(r) {
		return nil
	}
	src, err := importer.ScanFiles(r.Dir, r.abs())
	if err != nil {
		return nil
	}
	var matches []importer.Match
	if len(src.Files) > 0 {
		lctx, cancel := context.WithTimeout(ctx, lookupTimeout)
		defer cancel()
		if matches, err = s.lookupLeftover(lctx, r, src.Files); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.log.Debug("leftover lookup failed", "err", err)
			return errMusicBrainzAway
		}
	}
	s.leftovers.mu.Lock()
	defer s.leftovers.mu.Unlock()
	now, err := s.leftover(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if now.Status != LeftoverNew || now.Sig != r.Sig {
		return nil
	}
	now.setMatches(matches, src)
	now.Status = LeftoverOpen
	return s.saveMatch(ctx, now)
}

// lookupLeftover finds the release group of an item (by the release ID in the
// tags, else by searching the names of the tags and of the folder) and
// compares the files with its releases, best first. No result is no error.
func (s *Service) lookupLeftover(ctx context.Context, r *leftoverRow, files []importer.File) ([]importer.Match, error) {
	group := ""
	tagged := map[string]int{}
	for _, f := range files {
		if uuidRe.MatchString(f.AlbumMBID) {
			tagged[f.AlbumMBID]++
		}
	}
	for id, n := range tagged {
		if n*2 <= len(files) {
			continue
		}
		rel, err := s.mb.Release(ctx, id)
		switch {
		case errors.Is(err, musicbrainz.ErrNotFound):
		case err != nil:
			return nil, err
		default:
			group = rel.ReleaseGroup.ID
		}
	}
	if group == "" {
		folderArtist, folderAlbum, _ := r.group().FolderNames()
		tried := map[string]bool{}
		for _, n := range [][2]string{{r.Artist, r.Album}, {folderArtist, folderAlbum}} {
			artist, album := n[0], n[1]
			if album == "" || metadata.IsUnknown(album) || tried[artist+"\x1f"+album] {
				continue
			}
			tried[artist+"\x1f"+album] = true
			info := metadata.Album{Title: album, Artist: artist, Year: r.Year, Tracks: len(files)}
			q := "release:" + musicbrainz.Quote(album)
			if !info.Various() {
				q += " AND artist:" + musicbrainz.Quote(artist)
			}
			found, err := s.mb.SearchReleases(ctx, q, 25)
			if err != nil {
				return nil, err
			}
			if best, ok := metadata.BestRelease(info, found); ok {
				group = best.Release.ReleaseGroup.ID
				break
			}
		}
	}
	if group == "" {
		return nil, nil
	}
	lib, err := s.libraryAlbumOf(ctx, group)
	if err != nil {
		return nil, err
	}
	matches, err := s.findMatches(ctx, importJob{MBID: group, Upgrade: lib.Tracks > 0}, files)
	if errors.Is(err, errNoRelease) {
		return nil, nil
	}
	return matches, err
}

// setMatches puts the comparison into the row, the best match first.
func (r *leftoverRow) setMatches(matches []importer.Match, src importer.Source) {
	r.LookedUp = true
	r.Unreadable = len(src.Unreadable)
	r.Report = ImportReport{Files: len(src.Files), Reasons: []Reason{}}
	r.Group, r.Release, r.MatchArtist, r.MatchAlbum, r.MatchDay, r.Auto, r.Pairs, r.Quality = "", "", "", "", "", false, 0, 0
	reason := func(x Reason) { r.Report.Reasons = append(r.Report.Reasons, x) }
	if len(src.Unreadable) > 0 {
		reason(Reason{Code: ReasonUnreadable, Detail: strings.Join(src.Unreadable[:min(len(src.Unreadable), 3)], ", "), N: len(src.Unreadable)})
	}
	if len(matches) == 0 {
		reason(Reason{Code: ReasonNoRelease})
		return
	}
	for i, m := range matches {
		r.Report.Candidates = append(r.Report.Candidates, candidateOf(m, src.Files, i == 0))
	}
	best := matches[0]
	rel := best.Release
	r.Group, r.Release = strings.ToLower(rel.ReleaseGroup.ID), strings.ToLower(rel.ID)
	r.MatchArtist, r.MatchAlbum, r.MatchDay = musicbrainz.CreditName(rel.ArtistCredit), rel.Title, rel.Date
	r.Auto, r.Pairs, r.Quality = best.Auto(), len(best.Pairs), best.Quality
	if len(best.Missing) > 0 {
		reason(Reason{Code: ReasonMissingTracks, N: len(best.Missing)})
	}
	if len(best.Extra) > 0 {
		reason(Reason{Code: ReasonExtraFiles, N: len(best.Extra)})
	}
	if best.DiscMismatch {
		reason(Reason{Code: ReasonDiscMismatch})
	}
	if best.Confidence < importer.Confident {
		reason(Reason{Code: ReasonLowConfidence, N: int(best.Confidence*100 + 0.5)})
	}
}

// saveMatch classifies a freshly compared row and writes it.
func (s *Service) saveMatch(ctx context.Context, r *leftoverRow) error {
	c, err := s.classify(ctx, r)
	if err != nil {
		return err
	}
	r.apply(c)
	if _, err := s.pool.Exec(ctx, `
		UPDATE leftover_items SET status = $2, looked_up = true, release_group_mbid = nullif($3, '')::uuid, release_mbid = nullif($4, '')::uuid,
		       match_artist = $5, match_album = $6, match_date = $7, auto = $8, pairs = $9, quality = $10, unreadable = $11,
		       import_dir = $12, error = '', error_detail = '' WHERE id = $1`,
		r.ID, r.Status, r.Group, r.Release, r.MatchArtist, r.MatchAlbum, r.MatchDay, r.Auto, r.Pairs, r.Quality, r.Unreadable, r.ImportDir); err != nil {
		return err
	}
	return s.saveClass(ctx, r)
}
