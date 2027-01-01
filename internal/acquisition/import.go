package acquisition

import (
	"context"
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
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/release"
	"github.com/jeansy91/fjolka/internal/scanner"
)

// More download states, see migration 0015.
const (
	DownloadImporting     = "importing"
	DownloadImportBlocked = "import_blocked"
	// DownloadSetAside: the release didn't fit, its files are kept while the
	// next one is tried (migration 0028).
	DownloadSetAside = "set_aside"
)

var (
	// ErrNotBlocked means the download is not waiting for a decision about its import.
	ErrNotBlocked = errors.New("the import is not waiting for a decision")
)

// Reason codes of a blocked import. Detail and N say more.
const (
	ReasonOutsideDownloads = "outside_downloads" // detail: the allowed folders
	ReasonSourceMissing    = "source_missing"    // detail: the folder as Fjolka looks for it
	ReasonNoAudio          = "no_audio"          // N: files that were ignored
	ReasonUnreadable       = "unreadable"        // detail: file names
	ReasonOffline          = "offline"           // online lookups are switched off
	ReasonNoRelease        = "no_release"        // MusicBrainz has no release of the album
	ReasonLowConfidence    = "low_confidence"    // N: percent
	ReasonNoLengths        = "no_lengths"        // found by a rough name, too few lengths to check it
	ReasonMissingTracks    = "missing_tracks"    // N tracks without a file
	ReasonExtraFiles       = "extra_files"       // N files without a track
	ReasonDiscMismatch     = "disc_mismatch"     // the files come from another number of discs
	ReasonInLibrary        = "already_in_library"
	ReasonTargetExists     = "target_exists"     // detail: path in the library
	ReasonTemplateConflict = "template_conflict" // two files get the same name
	ReasonWriteFailed      = "write_failed"      // detail: the error
	ReasonWrongRelease     = "wrong_release"
	ReasonBadTemplate      = "bad_template"   // detail: what is wrong
	ReasonNotBetter        = "not_better"     // an upgrade that isn't better; detail: "old>new" format codes
	ReasonFewerTracks      = "fewer_tracks"   // an upgrade with fewer tracks than the library; detail: "old>new"
	ReasonUpgradeUnsafe    = "upgrade_unsafe" // the old files can't be replaced safely; detail: what is wrong
)

// Reasons for waiting without blocking, kept in the download's error field.
const (
	ErrLibraryNotWritable = "library_not_writable"
	ErrLibraryMissing     = "library_missing"
	ErrMusicBrainzDown    = "musicbrainz_unavailable"
)

// Reason says why an import is blocked.
type Reason struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
	N      int    `json:"n,omitempty"`
}

// ImportRow compares one track of a release with the file matched to it.
// Either side can be empty: a missing file, or a file without a track.
type ImportRow struct {
	Disc     int    `json:"disc,omitempty"`
	Track    int    `json:"track,omitempty"`
	Title    string `json:"title,omitempty"`
	LengthMS int    `json:"lengthMs,omitempty"`
	// File is the file name below the download folder, FileTitle its title tag.
	File      string  `json:"file,omitempty"`
	FileTitle string  `json:"fileTitle,omitempty"`
	FileMS    int     `json:"fileMs,omitempty"`
	Score     float64 `json:"score,omitempty"`
}

// ImportCandidate is a release the files were compared with.
type ImportCandidate struct {
	MBID           string  `json:"mbid"`
	Title          string  `json:"title"`
	Artist         string  `json:"artist"`
	Date           string  `json:"date,omitempty"`
	Country        string  `json:"country,omitempty"`
	Format         string  `json:"format,omitempty"`
	Disambiguation string  `json:"disambiguation,omitempty"`
	Status         string  `json:"status,omitempty"`
	Tracks         int     `json:"tracks"`
	Discs          int     `json:"discs"`
	Confidence     float64 `json:"confidence"`
	Missing        int     `json:"missing"`
	Extra          int     `json:"extra"`
	// Best marks the release the importer would take.
	Best bool        `json:"best,omitempty"`
	Rows []ImportRow `json:"rows"`
}

// ImportReport is what the importer found out; it explains a blocked import.
type ImportReport struct {
	Reasons []Reason `json:"reasons"`
	// Files is the number of audio files in the download.
	Files      int               `json:"files"`
	Candidates []ImportCandidate `json:"candidates,omitempty"`
	// Audiobook says whether the matched release is an audiobook or an audio
	// drama; nil when nothing was matched or it was matched before this was
	// recorded. Only leftovers use it.
	Audiobook *bool `json:"audiobook,omitempty"`
	// lengths are the playing times of all files, 0 when unknown; only
	// looksLikeSingle and looksIncomplete need them, and Rows are capped.
	lengths []int
}

// ImportItem is a blocked import for the review list.
type ImportItem struct {
	Download
	Report ImportReport `json:"report"`
}

const maxRowsPerCandidate = 120

func candidateOf(m importer.Match, files []importer.File, best bool) ImportCandidate {
	rel := m.Release
	c := ImportCandidate{
		MBID: rel.ID, Title: rel.Title, Artist: musicbrainz.CreditName(rel.ArtistCredit), Date: rel.Date, Country: rel.Country,
		Disambiguation: rel.Disambiguation, Status: rel.Status, Tracks: len(m.Tracks), Discs: len(rel.Media),
		Confidence: round2(m.Confidence), Missing: len(m.Missing), Extra: len(m.Extra), Best: best,
	}
	if len(rel.Media) > 0 {
		c.Format = rel.Media[0].Format
	}
	byTrack := map[int]importer.Pair{}
	for _, p := range m.Pairs {
		byTrack[p.Track] = p
	}
	for i, t := range m.Tracks {
		if len(c.Rows) >= maxRowsPerCandidate {
			break
		}
		row := ImportRow{Disc: t.Disc, Track: t.Pos, Title: t.Title, LengthMS: t.LengthMS}
		if p, ok := byTrack[i]; ok {
			f := files[p.File]
			row.File, row.FileTitle, row.FileMS, row.Score = f.Rel, f.Title, f.DurationMS, round2(p.Score)
		}
		c.Rows = append(c.Rows, row)
	}
	for _, i := range m.Extra {
		if len(c.Rows) >= maxRowsPerCandidate {
			break
		}
		f := files[i]
		c.Rows = append(c.Rows, ImportRow{File: f.Rel, FileTitle: f.Title, FileMS: f.DurationMS})
	}
	return c
}

func round2(f float64) float64 { return float64(int(f*100+0.5)) / 100 }

// importJob is a completed download the importer works on.
type importJob struct {
	ID         int64
	MBID       string
	Album      string
	Artist     string
	Protocol   string
	ClientID   *int64
	ClientRef  string
	ClientPath string
	Forced     string
	ImportDir  string
	// Placed are the files (below the library, with "/") an earlier run of
	// this import planned to write.
	Placed []string
	// Tracked, Written and Complete are the earlier run's record, see
	// import_record.go.
	Tracked  bool
	Written  map[string][]fileID
	Complete bool
	// Upgrade: the album is in the library and the files replace it.
	Upgrade bool
	// Whole: without a perfect fit, an unanswered lookup fails the search for a
	// release instead of leaving that release out. For callers that try again.
	Whole bool
	// PrimaryType of the release group: Album, EP, Single ..., "" if unknown.
	PrimaryType string
	// Title is the title of the release that was downloaded.
	Title string
	// Manual: an admin chose the release, so it isn't judged by its quality.
	Manual bool
	// Files limits the import to these files (leftover items).
	Files []string
}

// importOutcome is how an import ended.
type importOutcome struct {
	// done: files are in the library.
	done bool
	// blocked: an admin has to decide; report says why.
	blocked *ImportReport
	// retryAfter > 0: a temporary problem; errCode names it.
	retryAfter time.Duration
	errCode    string
	// albumDir is the folder the album went to.
	albumDir string
	mode     string
	summary  *ImportSummary
}

const (
	maxLookups       = 5
	perSignature     = 3
	lookupTimeout    = 4 * time.Minute
	retryLibrary     = 2 * time.Minute
	retryMusicBrainz = 10 * time.Minute
)

// importNext imports the oldest finished download that is due, if any.
// It reports whether it did something.
func (s *Service) importNext(ctx context.Context) (bool, error) {
	if s.libraryDir == "" || len(s.downloadsDirs) == 0 {
		return false, nil
	}
	var j importJob
	var rawSummary []byte
	err := s.pool.QueryRow(ctx, `
		UPDATE downloads SET status = 'importing', error = '', updated_at = $1
		 WHERE id = (SELECT id FROM downloads
		              WHERE status = 'completed' AND (import_retry_at IS NULL OR import_retry_at <= $1)
		              ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, release_group_mbid::text, title, protocol, client_id, client_ref, client_path, coalesce(import_release_mbid::text, ''), import_dir, import_summary, manual`,
		s.now()).Scan(&j.ID, &j.MBID, &j.Title, &j.Protocol, &j.ClientID, &j.ClientRef, &j.ClientPath, &j.Forced, &j.ImportDir, &rawSummary, &j.Manual)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if len(rawSummary) > 0 {
		var prev ImportSummary
		if json.Unmarshal(rawSummary, &prev) == nil {
			j.Placed, j.Tracked, j.Written, j.Complete = prev.Placed, prev.Tracked, prev.Written, prev.Complete
		}
	}
	if err := s.pool.QueryRow(ctx, `
		SELECT w.title, w.artist_name, w.upgrade, coalesce(nullif(w.primary_type, ''), c.primary_type, '')
		  FROM wanted_albums w LEFT JOIN catalog_release_groups c ON c.mbid = w.release_group_mbid
		 WHERE w.release_group_mbid = $1`, j.MBID).Scan(&j.Album, &j.Artist, &j.Upgrade, &j.PrimaryType); err != nil {
		s.releaseImport(ctx, j.ID)
		return true, err
	}
	out := s.runImport(ctx, j)
	// Whatever happened, the download doesn't stay "importing".
	fctx := context.WithoutCancel(ctx)
	switch {
	case out.done:
		if err := s.finishImported(fctx, j, out); err != nil {
			s.releaseImport(fctx, j.ID)
			return true, err
		}
		s.log.Info("imported", "album", j.Album, "artist", j.Artist, "to", out.albumDir, "mode", out.mode)
		s.notifyImported()
	case out.blocked != nil:
		// A release the job chose that doesn't fit makes room for the next one.
		if !j.Manual && j.Forced == "" && isMisfit(out.blocked) {
			if code := s.unusable(fctx, j, out.blocked); code != "" {
				dropped, err := s.dropUnusable(fctx, j, out.blocked, code)
				if err != nil {
					s.releaseImport(fctx, j.ID)
					return true, err
				}
				if dropped {
					s.log.Info("the download is of no use, deleted", "album", j.Album, "artist", j.Artist, "why", code)
					return true, nil
				}
			}
			aside, err := s.setAside(fctx, j, out.blocked)
			if err != nil {
				s.releaseImport(fctx, j.ID)
				return true, err
			}
			if aside {
				s.log.Info("the release doesn't fit, trying the next", "album", j.Album, "artist", j.Artist)
				return true, nil
			}
		}
		s.blockImport(fctx, j, out.blocked)
		codes := make([]string, 0, len(out.blocked.Reasons))
		for _, r := range out.blocked.Reasons {
			codes = append(codes, r.Code)
		}
		s.log.Warn("import needs a decision", "album", j.Album, "artist", j.Artist, "reasons", strings.Join(codes, ","))
	default:
		s.retryImportLater(fctx, j.ID, out.errCode, out.retryAfter)
		s.log.Warn("import waits", "album", j.Album, "why", out.errCode, "retry", out.retryAfter)
	}
	return true, nil
}

// unusable says why a release that doesn't fit is deleted instead of set
// aside, "" when it is not.
func (s *Service) unusable(ctx context.Context, j importJob, rep *ImportReport) string {
	if looksLikeSingle(j.PrimaryType, rep) {
		return errSingle
	}
	// Files an earlier run put into the library need a person, not a new search.
	if !looksIncomplete(rep) || len(s.placedFiles(j)) > 0 {
		return ""
	}
	if cfg, err := s.ImportSettings(ctx); err != nil || !cfg.DeleteIncomplete {
		return ""
	}
	return errIncomplete
}

// releaseImport puts an "importing" download back in the queue.
func (s *Service) releaseImport(ctx context.Context, id int64) {
	_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE downloads SET status = 'completed' WHERE id = $1 AND status = 'importing'`, id)
}

func (s *Service) retryImportLater(ctx context.Context, id int64, code string, after time.Duration) {
	if after <= 0 {
		after = retryLibrary
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE downloads SET status = 'completed', error = $2, import_retry_at = $3, updated_at = $4 WHERE id = $1 AND status = 'importing'`,
		id, code, s.now().Add(after), s.now())
	if err != nil {
		s.log.Warn("record import delay", "err", err)
	}
}

func (s *Service) blockImport(ctx context.Context, j importJob, rep *ImportReport) {
	b, _ := json.Marshal(rep)
	_, err := s.pool.Exec(ctx, `
		UPDATE downloads SET status = 'import_blocked', import_report = $2, error = '', import_retry_at = NULL, updated_at = $3
		 WHERE id = $1 AND status = 'importing'`, j.ID, b, s.now())
	if err != nil {
		s.log.Warn("record blocked import", "err", err)
	}
}

// finishImported records a successful import and tidies the client.
func (s *Service) finishImported(ctx context.Context, j importJob, out importOutcome) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	now := s.now()
	var summary []byte
	if out.summary != nil {
		summary, _ = json.Marshal(out.summary)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE downloads SET status = 'imported', import_report = NULL, error = '', import_retry_at = NULL, import_dir = $2,
		       imported_at = $3, updated_at = $3, import_summary = $4 WHERE id = $1`, j.ID, out.albumDir, now, summary); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE wanted_albums SET status = 'imported', status_detail = '', upgrade = false, upgrade_retry_at = NULL, status_changed_at = $2 WHERE release_group_mbid = $1`, j.MBID, now); err != nil {
		return err
	}
	// It is in the library again, so no longer one to keep away.
	if _, err := tx.Exec(ctx, `DELETE FROM deleted_albums WHERE release_group_mbid = $1`, j.MBID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM skipped_eps WHERE release_group_mbid = $1`, j.MBID); err != nil {
		return err
	}
	dropped, err := s.dropSetAside(ctx, tx, j.MBID)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.removeDropped(ctx, dropped)
	cfg, err := s.ImportSettings(ctx)
	if err == nil && j.ClientID != nil {
		usenet := j.Protocol == "usenet"
		remove := cfg.RemoveFromClient && (out.mode == importer.ModeMove || usenet)
		// Removed means gone: SABnzbd would otherwise only archive the entry.
		purge := usenet && (remove || cfg.ClearHistory)
		if remove || purge {
			// Clearing the history alone leaves the files where they are.
			s.removeFromClient(ctx, j.ClientID, j.ClientRef, downloadclient.RemoveOptions{DeleteFiles: remove, PurgeHistory: purge})
		}
	}
	s.notifyAlbum(ctx, out.albumDir)
	return nil
}

// localSource is the folder or file of a finished download as Fjolka sees it.
func (s *Service) localSource(ctx context.Context, j importJob) (path, mappedRoot string) {
	path = j.ClientPath
	if j.ClientID != nil {
		if c, err := s.clientRow(ctx, *j.ClientID); err == nil && c.RemotePath != "" {
			if p, ok := importer.MapPath(c.RemotePath, c.LocalPath, path); ok {
				return p, c.LocalPath
			}
		}
	}
	return path, ""
}

func (s *Service) modeFor(cfg ImportSettings, protocol string) string {
	if protocol == protocolFolder {
		return importer.ModeMove
	}
	if protocol == "usenet" {
		return cfg.ModeUsenet
	}
	return cfg.ModeTorrent
}

// scanDone lets the scanner read the new album. When that fails the files are
// in place anyway and the next scan picks them up.
func (s *Service) scanDone(ctx context.Context, dir string, reread bool) {
	if s.scan == nil {
		return
	}
	var err error
	for range 45 { // a running scan is waited for, up to 90 seconds
		if err = s.scan(ctx, dir, reread); !isScanBusy(err) {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
	if err != nil {
		s.log.Warn("scan of the imported album failed, the next scan will find it", "dir", dir, "err", err)
	}
}

func isScanBusy(err error) bool {
	return errors.Is(err, scanner.ErrRunning)
}

// removeSource deletes what a move took over. The download folder itself
// goes only when it is a folder of this download, not the one shared by all.
func (s *Service) removeSource(ctx context.Context, local, mappedRoot string, files []string) {
	importer.RemoveSource(local, files, s.keepSourceRoot(ctx, local, mappedRoot))
}

// keepSourceRoot says whether the folder of a download must stay even when
// the import leaves it empty: the folders all downloads share (a downloads
// folder, the local folder of a path mapping, the save path of a client), the
// library, and a single file's folder. Only files the import moved and the
// folders that are empty afterwards are ever deleted, nothing is removed
// recursively.
func (s *Service) keepSourceRoot(ctx context.Context, local, mappedRoot string) bool {
	if fi, err := os.Lstat(local); err != nil || !fi.IsDir() {
		return true
	}
	same := func(p string) bool {
		if p == "" {
			return false
		}
		if r, err := resolvePath(p); err == nil {
			p = r
		}
		return filepath.Clean(p) == filepath.Clean(local)
	}
	if same(mappedRoot) || same(s.libraryDir) || importer.Under(local, s.libraryDir) || importer.Under(s.libraryDir, local) {
		return true
	}
	if slices.ContainsFunc(s.downloadsDirs, same) {
		return true
	}
	rows, err := s.pool.Query(ctx, `SELECT save_path, local_path FROM download_clients`)
	if err != nil {
		return true
	}
	defer rows.Close()
	for rows.Next() {
		var save, mapped string
		if rows.Scan(&save, &mapped) != nil || same(save) || same(mapped) {
			return true
		}
	}
	return rows.Err() != nil
}

// placedFiles lists the library files an earlier run of this import wrote,
// as far as they exist. They are checked to lie in the album folder and to be
// regular files; nothing else is ever handed to finishAlbum.
func (s *Service) placedFiles(j importJob) []string {
	dir := j.ImportDir
	if dir == "" || dir == s.libraryDir || !importer.Under(s.libraryDir, dir) {
		return nil
	}
	var out []string
	for _, rel := range j.Placed {
		p := filepath.Join(s.libraryDir, filepath.FromSlash(rel))
		if !importer.Under(dir, p) || p == dir {
			continue
		}
		if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() {
			out = append(out, p)
		}
	}
	return out
}

func scrubLibrary(msg, lib string) string {
	return strings.ReplaceAll(msg, lib+string(filepath.Separator), "")
}

// commonDir is the folder all paths are in.
func commonDir(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	dir := filepath.Dir(paths[0])
	for _, p := range paths[1:] {
		for !importer.Under(dir, p) {
			dir = filepath.Dir(dir)
		}
	}
	return dir
}

var (
	errNoRelease  = errors.New("musicbrainz has no release of this album")
	errWrongGroup = errors.New("release of another album")
	// errDatabase marks a failed query among the lookups.
	errDatabase = errors.New("database")
)

// findMatches compares the files with releases of the album's release group,
// best first. With a release chosen by an admin only that one is looked at.
// Looking releases up costs MusicBrainz requests, which are paced by the
// client, so only a few of the most promising releases are fetched.
func (s *Service) findMatches(ctx context.Context, j importJob, files []importer.File) ([]importer.Match, error) {
	if j.Forced != "" {
		rel, err := s.mb.Release(ctx, j.Forced)
		if errors.Is(err, musicbrainz.ErrNotFound) {
			return nil, errNoRelease
		}
		if err != nil {
			return nil, err
		}
		if !strings.EqualFold(rel.ReleaseGroup.ID, j.MBID) {
			// MusicBrainz may have merged the wanted group into the release's;
			// it then answers for the old ID with the new one.
			g, err := s.mb.ReleaseGroupByID(ctx, j.MBID)
			if errors.Is(err, musicbrainz.ErrNotFound) {
				return nil, errWrongGroup
			}
			if err != nil {
				return nil, err
			}
			if !strings.EqualFold(g.ID, rel.ReleaseGroup.ID) {
				return nil, errWrongGroup
			}
		}
		return []importer.Match{importer.Evaluate(files, rel)}, nil
	}
	list, err := s.mb.ReleasesOfGroupWithMedia(ctx, j.MBID)
	if errors.Is(err, musicbrainz.ErrNotFound) {
		return nil, errNoRelease
	}
	if err != nil {
		return nil, err
	}
	type entry struct {
		rel   musicbrainz.Release
		rough int
		pref  []int
	}
	var entries []entry
	for _, r := range list {
		if r.Tracks() == 0 {
			continue
		}
		entries = append(entries, entry{r, importer.Rough(r, len(files)), importer.Prefer(&r, files)})
	}
	if len(entries) == 0 {
		return nil, errNoRelease
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		if a.rough != b.rough {
			return a.rough - b.rough
		}
		if c := slices.Compare(b.pref, a.pref); c != 0 {
			return c
		}
		return strings.Compare(a.rel.Date+a.rel.ID, b.rel.Date+b.rel.ID)
	})
	// An upgrade takes the release the library has, when it fits, and never
	// prefers one with fewer tracks.
	var lib libraryAlbum
	if j.Upgrade {
		if lib, err = s.libraryAlbumOf(ctx, j.MBID); err != nil {
			return nil, fmt.Errorf("%w: %w", errDatabase, err)
		}
	}
	var out []importer.Match
	perSig := map[string]int{}
	var lastErr error
	var unanswered error // the last failure that isn't "not found"
	perfect := false
	if lib.Release != "" {
		full, err := s.mb.Release(ctx, lib.Release)
		switch {
		case err == nil && strings.EqualFold(full.ReleaseGroup.ID, j.MBID) && len(importer.Tracks(full)) > 0:
			m := importer.Evaluate(files, full)
			if m.Auto() && len(m.Pairs) >= lib.Tracks {
				return []importer.Match{m}, nil
			}
			out = append(out, m)
		case err != nil && !errors.Is(err, musicbrainz.ErrNotFound):
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr, unanswered = err, err
		}
	}
	for _, e := range entries {
		if len(out) >= maxLookups {
			break
		}
		if slices.ContainsFunc(out, func(m importer.Match) bool { return m.Release.ID == e.rel.ID }) {
			continue
		}
		sig := importer.Signature(e.rel)
		if perSig[sig] >= perSignature {
			continue
		}
		perSig[sig]++
		full, err := s.mb.Release(ctx, e.rel.ID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = err
			if !errors.Is(err, musicbrainz.ErrNotFound) {
				unanswered = err
			}
			continue
		}
		m := importer.Evaluate(files, full)
		out = append(out, m)
		if m.Auto() && m.Confidence >= 0.95 && (lib.Tracks == 0 || len(m.Tracks) == lib.Tracks) {
			perfect = true
			break // a perfect fit, the other editions can't do better
		}
	}
	if j.Whole && !perfect && unanswered != nil {
		return nil, unanswered
	}
	if len(out) == 0 {
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, errNoRelease
	}
	importer.Rank(out)
	if j.Upgrade {
		rankUpgrade(out, lib)
	}
	return out, nil
}

// rankUpgrade moves the matches an upgrade can use to the front, keeping the
// order of importer.Rank otherwise: those that need no decision, among them
// those that keep all tracks, the library's own release, and (among equally
// close ones) the one with as many tracks as the library.
func rankUpgrade(ms []importer.Match, lib libraryAlbum) {
	rank := func(m importer.Match) int {
		switch {
		case !m.Auto():
			return 3
		case len(m.Pairs) < lib.Tracks:
			return 2
		case lib.Release != "" && strings.EqualFold(m.Release.ID, lib.Release):
			return 0
		}
		return 1
	}
	slices.SortStableFunc(ms, func(a, b importer.Match) int { return rank(a) - rank(b) })
	if len(ms) == 0 || rank(ms[0]) != 1 {
		return
	}
	best := ms[0].Confidence
	i := slices.IndexFunc(ms, func(m importer.Match) bool {
		return rank(m) == 1 && len(m.Tracks) == lib.Tracks && best-m.Confidence <= 0.02
	})
	if i > 0 {
		m := ms[i]
		copy(ms[1:i+1], ms[:i])
		ms[0] = m
	}
}

// nextImportIn is the time until a delayed import is due again, 0 if none waits.
func (s *Service) nextImportIn(ctx context.Context) time.Duration {
	var at *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT min(import_retry_at) FROM downloads WHERE status = 'completed' AND import_retry_at IS NOT NULL`).Scan(&at); err != nil || at == nil {
		return 0
	}
	return max(at.Sub(s.now()), time.Second)
}

// ---- decisions of an admin --------------------------------------------------

// ImportReview lists the downloads whose import waits for a decision, oldest first.
func (s *Service) ImportReview(ctx context.Context) ([]ImportItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+downloadCols+`, d.import_report FROM `+downloadFrom+` WHERE d.status = 'import_blocked' ORDER BY d.updated_at, d.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ImportItem{}
	for rows.Next() {
		var it ImportItem
		var raw []byte
		d := &it.Download
		var summary []byte
		if err := rows.Scan(&d.ID, &d.MBID, &d.Album, &d.Artist, &d.Title, &d.Indexer, &d.Protocol, &d.Format, &d.Score, &d.Size,
			&d.Client, &d.Status, &d.Progress, &d.Speed, &d.ETA, &d.Error, &d.Manual, &d.CreatedAt, &d.UpdatedAt, &d.CompletedAt, &d.Path, &summary, &d.AlbumID, &raw); err != nil {
			return nil, err
		}
		d.FormatLabel = formatLabel(d.Format)
		it.Report.Reasons = []Reason{}
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &it.Report)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// ImportWith imports a blocked download with the release an admin chose.
func (s *Service) ImportWith(ctx context.Context, id int64, releaseMBID string) error {
	releaseMBID, err := NormalizeID(releaseMBID)
	if err != nil {
		return err
	}
	return s.requeueImport(ctx, id, &releaseMBID)
}

// RecheckImport lets the importer look at a blocked download again from scratch.
func (s *Service) RecheckImport(ctx context.Context, id int64) error {
	return s.requeueImport(ctx, id, nil)
}

func (s *Service) requeueImport(ctx context.Context, id int64, release *string) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE downloads SET status = 'completed', import_release_mbid = $2::uuid, import_report = NULL, error = '', import_retry_at = NULL, updated_at = $3
		 WHERE id = $1 AND status = 'import_blocked'`, id, release, s.now())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if _, err := s.download(ctx, id); err != nil {
			return err
		}
		return ErrNotBlocked
	}
	s.Kick()
	return nil
}

// DiscardImport gives up on a blocked download: the release is blocklisted,
// removed from its client (with the files) and the album is searched again.
// When the import was stopped because the album is in the library, another
// release would end the same way: the album is not searched again, as after
// CancelDownload.
func (s *Service) DiscardImport(ctx context.Context, id int64) error {
	d, ref, clientID, err := s.downloadRef(ctx, id)
	if err != nil {
		return err
	}
	if d.Status != DownloadImportBlocked {
		return ErrNotBlocked
	}
	var raw []byte
	if err := s.pool.QueryRow(ctx, `SELECT import_report FROM downloads WHERE id = $1`, id).Scan(&raw); err != nil {
		return err
	}
	var rep ImportReport
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &rep)
	}
	if slices.ContainsFunc(rep.Reasons, func(r Reason) bool { return r.Code == ReasonInLibrary }) {
		return s.discardInLibrary(ctx, d, ref, clientID)
	}
	if !s.downloadFailed(ctx, activeRef{id: d.ID, mbid: d.MBID, clientID: clientID, ref: ref, status: d.Status}, errDiscarded) {
		return ErrNotBlocked
	}
	s.removeDropped(ctx, []clientItem{{id: d.ID, protocol: d.Protocol, client: clientID, ref: ref, path: d.Path, title: d.Title}})
	s.Kick()
	return nil
}

// discardInLibrary discards a download of an album the library has.
func (s *Service) discardInLibrary(ctx context.Context, d Download, ref string, clientID *int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	tag, err := tx.Exec(ctx, `UPDATE downloads SET status = 'failed', error = $2, speed = 0, eta = -1, updated_at = $3 WHERE id = $1 AND status = 'import_blocked'`,
		d.ID, errDiscarded, s.now())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotBlocked
	}
	if _, err := tx.Exec(ctx, `
		UPDATE wanted_albums SET status = 'failed', status_detail = 'cancelled', status_changed_at = $2
		 WHERE release_group_mbid = $1 AND status IN `+ActiveWantedSQL, d.MBID, s.now()); err != nil {
		return err
	}
	dropped, err := s.dropSetAside(ctx, tx, d.MBID)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.removeDropped(ctx, append(dropped, clientItem{id: d.ID, protocol: d.Protocol, client: clientID, ref: ref, path: d.Path, title: d.Title}))
	return nil
}

func formatLabel(code string) string {
	if code == "" {
		return ""
	}
	return release.Label(code)
}
