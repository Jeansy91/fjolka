package acquisition

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/release"
	"github.com/jeansy91/fjolka/internal/scanner"
	"github.com/jeansy91/fjolka/internal/textnorm"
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
	// Upgrade: the album is in the library and the files replace it.
	Upgrade bool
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
			j.Placed = prev.Placed
		}
	}
	if err := s.pool.QueryRow(ctx, `SELECT title, artist_name, upgrade FROM wanted_albums WHERE release_group_mbid = $1`, j.MBID).Scan(&j.Album, &j.Artist, &j.Upgrade); err != nil {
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
	dropped, err := s.dropSetAside(ctx, tx, j.MBID)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.removeDropped(ctx, dropped)
	cfg, err := s.ImportSettings(ctx)
	if err == nil && cfg.RemoveFromClient && j.ClientID != nil && (out.mode == importer.ModeMove || j.Protocol == "usenet") {
		s.removeFromClient(ctx, j.ClientID, j.ClientRef, true)
	}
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

// runImport does the work for one download. Every step either hands its result
// to the next one or returns the outcome the import ends with.
func (s *Service) runImport(ctx context.Context, j importJob) importOutcome {
	setup, stop := s.prepareImport(ctx, j)
	if stop != nil {
		return *stop
	}
	src, stop := s.readImportSource(ctx, j, setup)
	if stop != nil {
		return *stop
	}
	match, rep, stop := s.matchImport(ctx, j, src.Files)
	if stop != nil {
		return *stop
	}
	plan, stop := s.planImport(ctx, j, setup.tpl, src.Files, match, rep)
	if stop != nil {
		return *stop
	}
	written, stop := s.writeImport(ctx, j, setup, plan, rep)
	if stop != nil {
		return *stop
	}
	return s.finishImport(ctx, j, setup, src.Cover, plan, written)
}

// importSetup is what is known about an import before its files are looked at.
type importSetup struct {
	cfg    ImportSettings
	tpl    *importer.Template
	policy importer.TagPolicy
	mode   string
	// local is the download as Fjolka sees it, mappedRoot the local folder of
	// the client's path mapping ("" without one). Both are checked to lie in a
	// downloads folder.
	local, mappedRoot string
}

// prepareImport makes sure the library can be written, reads the settings and
// finds the download.
func (s *Service) prepareImport(ctx context.Context, j importJob) (importSetup, *importOutcome) {
	var none importSetup
	if err := importer.CheckWritable(s.libraryDir); err != nil {
		code := ErrLibraryNotWritable
		if errors.Is(err, importer.ErrNoLibrary) {
			code = ErrLibraryMissing
		}
		return none, retryOutcome(retryLibrary, code)
	}
	cfg, err := s.ImportSettings(ctx)
	if err != nil {
		return none, retryOutcome(retryLibrary, "settings")
	}
	tpl, err := importer.ParseTemplate(cfg.Template)
	if err != nil {
		return none, stopBlocked(Reason{Code: ReasonBadTemplate, Detail: err.Error()})
	}
	tpl = tpl.With(cfg.Replacements)
	policy := s.policyFor(cfg)
	mode := s.modeFor(cfg, j.Protocol)
	local, mappedRoot := s.localSource(ctx, j)
	if j.ClientPath != "" {
		safe, err := within(s.downloadsDirs, local)
		if err != nil {
			return none, stopBlocked(Reason{Code: ReasonOutsideDownloads, Detail: strings.Join(s.downloadsDirs, ", ")})
		}
		local = safe
		if mappedRoot != "" {
			if mr, err := within(s.downloadsDirs, mappedRoot); err == nil {
				mappedRoot = mr
			}
		}
	}
	return importSetup{cfg: cfg, tpl: tpl, policy: policy, mode: mode, local: local, mappedRoot: mappedRoot}, nil
}

// readImportSource reads the files of the download. When they are gone because
// an earlier run moved them already, that run is finished here.
func (s *Service) readImportSource(ctx context.Context, j importJob, setup importSetup) (importer.Source, *importOutcome) {
	var src importer.Source
	var err error
	if j.ClientPath == "" {
		err = importer.ErrNotFound
	} else {
		src, err = s.readSource(j, setup.local)
	}
	if err != nil {
		// A repeated run after a crash: the files were moved already.
		if files := s.placedFiles(j); len(files) > 0 {
			sum := &ImportSummary{Files: len(files), Placed: j.Placed}
			s.finishAlbum(ctx, j.ID, j.ImportDir, files, setup.cfg, "", sum)
			return src, &importOutcome{done: true, albumDir: j.ImportDir, mode: setup.mode, summary: sum}
		}
		return src, stopBlocked(Reason{Code: ReasonSourceMissing, Detail: setup.local})
	}
	if len(src.Files) == 0 && len(src.Unreadable) == 0 {
		return src, stopBlocked(Reason{Code: ReasonNoAudio, N: src.Ignored})
	}
	if len(src.Unreadable) > 0 {
		return src, stopBlocked(Reason{Code: ReasonUnreadable, Detail: strings.Join(src.Unreadable[:min(len(src.Unreadable), 3)], ", "), N: len(src.Unreadable)})
	}
	return src, nil
}

// matchImport finds the release the files are and judges whether it fits well
// enough. The report lists the releases compared; later steps add their
// reasons to it.
func (s *Service) matchImport(ctx context.Context, j importJob, files []importer.File) (importer.Match, *ImportReport, *importOutcome) {
	var none importer.Match
	rep := &ImportReport{Files: len(files)}
	if !s.online || s.mb == nil {
		return none, nil, rep.stop(Reason{Code: ReasonOffline})
	}

	mctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	matches, err := s.findMatches(mctx, j, files)
	cancel()
	switch {
	case errors.Is(err, errNoRelease):
		return none, nil, rep.stop(Reason{Code: ReasonNoRelease})
	case errors.Is(err, errWrongGroup):
		return none, nil, rep.stop(Reason{Code: ReasonWrongRelease})
	case err != nil:
		return none, nil, retryOutcome(retryMusicBrainz, ErrMusicBrainzDown)
	}
	best := matches[0]
	for i, m := range matches {
		rep.Candidates = append(rep.Candidates, candidateOf(m, files, i == 0))
	}
	if fits, reasons := judgeMatch(best, j.Forced != ""); !fits {
		return none, nil, rep.stop(reasons...)
	}
	return best, rep, nil
}

// judgeMatch says whether a match can be imported, and if not why it needs a
// decision. A release chosen by an admin only needs a file that fits one of its
// tracks.
func judgeMatch(best importer.Match, forced bool) (fits bool, why []Reason) {
	if forced {
		if len(best.Pairs) == 0 {
			return false, []Reason{{Code: ReasonLowConfidence, N: 0}}
		}
		return true, nil
	}
	if best.Auto() {
		return true, nil
	}
	var out []Reason
	if len(best.Missing) > 0 {
		out = append(out, Reason{Code: ReasonMissingTracks, N: len(best.Missing)})
	}
	if len(best.Extra) > 0 {
		out = append(out, Reason{Code: ReasonExtraFiles, N: len(best.Extra)})
	}
	if best.DiscMismatch {
		out = append(out, Reason{Code: ReasonDiscMismatch})
	}
	if best.Confidence < importer.Confident {
		out = append(out, Reason{Code: ReasonLowConfidence, N: int(best.Confidence*100 + 0.5)})
	}
	return false, out
}

// plannedFile is a downloaded file, the track it is and where it goes.
type plannedFile struct {
	file importer.File
	trk  importer.Track
	dst  string
}

// importPlan is what an import is going to write.
type importPlan struct {
	rel   *musicbrainz.Release
	files []plannedFile
	// dsts are the destinations of files, in the same order.
	dsts     []string
	albumDir string
	// mine are the files an earlier, interrupted run of this import wrote.
	mine map[string]bool
	// up is what an upgrade replaces, nil for an ordinary import.
	up *upgradePlan
}

// planImport names the files and checks that nothing is in their way.
func (s *Service) planImport(ctx context.Context, j importJob, tpl *importer.Template, files []importer.File, best importer.Match, rep *ImportReport) (importPlan, *importOutcome) {
	var none importPlan
	plan, reason := s.planNames(tpl, files, best)
	if reason != nil {
		return none, rep.stop(*reason)
	}
	// An interrupted import of this very download may replace the files it wrote itself.
	resume := j.ImportDir != "" && j.ImportDir == plan.albumDir
	if resume {
		for _, f := range s.placedFiles(j) {
			plan.mine[f] = true
		}
	}
	if j.Upgrade {
		up, rsn, err := s.planUpgrade(ctx, j, plan.rel, files, len(best.Pairs), resume)
		if err != nil {
			return none, retryOutcome(retryLibrary, "database")
		}
		if rsn != nil {
			return none, rep.stop(*rsn)
		}
		plan.up = up
	}
	if !resume && plan.up == nil {
		if in, err := s.inLibrary(ctx, j.MBID, plan.rel); err != nil {
			return none, retryOutcome(retryLibrary, "database")
		} else if in {
			return none, rep.stop(Reason{Code: ReasonInLibrary})
		}
		if importer.HasAudio(plan.albumDir) {
			return none, rep.stop(Reason{Code: ReasonInLibrary})
		}
	}
	for _, d := range plan.dsts {
		if plan.mine[d] || plan.up.owns(d) {
			continue
		}
		if _, err := os.Lstat(d); err == nil {
			return none, rep.stop(Reason{Code: ReasonTargetExists, Detail: strings.TrimPrefix(d, s.libraryDir+string(filepath.Separator))})
		}
	}
	return plan, nil
}

// planNames gives every matched file its path by the template, or says why the
// template can't be used. It touches nothing.
func (s *Service) planNames(tpl *importer.Template, files []importer.File, best importer.Match) (importPlan, *Reason) {
	plan := importPlan{rel: best.Release, mine: map[string]bool{}}
	seen := map[string]bool{}
	for _, p := range best.Pairs {
		f, t := files[p.File], best.Tracks[p.Track]
		data := importer.TrackData(plan.rel, t, f.Ext)
		data.BitDepth, data.SampleRate = f.BitDepth, f.SampleRate
		pl, err := importer.PlanRename(tpl, s.libraryDir, f.Path, data)
		if err != nil {
			return importPlan{}, &Reason{Code: ReasonBadTemplate, Detail: err.Error()}
		}
		rp, dst := pl.Rel, pl.To
		key := strings.ToLower(dst) // a case-insensitive file system would merge them
		if seen[key] {
			return importPlan{}, &Reason{Code: ReasonTemplateConflict, Detail: rp}
		}
		seen[key] = true
		plan.files = append(plan.files, plannedFile{f, t, dst})
		plan.dsts = append(plan.dsts, dst)
	}
	plan.albumDir = commonDir(plan.dsts)
	// The album gets a folder of its own, never the library folder itself.
	if plan.albumDir == "" || plan.albumDir == s.libraryDir || !importer.Under(s.libraryDir, plan.albumDir) {
		return importPlan{}, &Reason{Code: ReasonBadTemplate, Detail: "the files would land in the library folder itself, the template needs a folder for the album (die Vorlage braucht einen Ordner pro Album)"}
	}
	return plan, nil
}

// writtenImport is what writing the files of a plan left behind.
type writtenImport struct {
	sum *ImportSummary
	// backup holds the old files an upgrade replaces, nil for an ordinary import.
	backup *backup
}

// writeImport records the plan and places the tagged files in the library. A
// failed upgrade puts the library back as it was.
func (s *Service) writeImport(ctx context.Context, j importJob, setup importSetup, plan importPlan, rep *ImportReport) (writtenImport, *importOutcome) {
	var none writtenImport
	items, tagsCleaned := importItems(plan, setup.policy, setup.mode)
	sum := &ImportSummary{Files: len(plan.files), TagsCleaned: tagsCleaned}
	// What this import is about to write is recorded first, so a repeated run
	// may replace exactly these files and nothing else.
	sum.Placed = make([]string, len(plan.files))
	for i, p := range plan.files {
		sum.Placed[i] = filepath.ToSlash(strings.TrimPrefix(p.dst, s.libraryDir+string(filepath.Separator)))
	}
	pre, _ := json.Marshal(sum)
	if err := s.savePlan(ctx, j.ID, plan.albumDir, pre); err != nil {
		return none, retryOutcome(retryLibrary, "database")
	}
	var bk *backup
	if plan.up != nil {
		bk = newBackup(s.libraryDir, j.ID)
		if err := bk.moveAll(plan.up.collisions(plan.dsts, plan.mine)); err != nil {
			bk.restore()
			return none, rep.stop(Reason{Code: ReasonWriteFailed, Detail: scrubLibrary(err.Error(), s.libraryDir)})
		}
	}
	created := missing(plan.dsts)
	if _, err := importer.Place(j.ID, items); err != nil {
		code := ReasonWriteFailed
		detail := err.Error()
		if errors.Is(err, os.ErrExist) {
			code = ReasonTargetExists
		}
		if bk != nil {
			// Put the library back as it was: files this run created go, the old ones return.
			for _, d := range created {
				_ = os.Remove(d)
			}
			bk.restore()
		}
		return none, rep.stop(Reason{Code: code, Detail: scrubLibrary(detail, s.libraryDir)})
	}
	return writtenImport{sum: sum, backup: bk}, nil
}

// importItems are the files to place with their new tags. It also counts the
// files that had tags removed or stored them twice.
func importItems(plan importPlan, policy importer.TagPolicy, mode string) (items []importer.Item, tagsCleaned int) {
	items = make([]importer.Item, len(plan.files))
	for i, p := range plan.files {
		change := importer.BuildTags(p.file.Tags, plan.rel, p.trk, policy)
		report, err := importer.InspectTags(p.file.Path)
		clean := err == nil && report.Clean()
		if len(change.Removed) > 0 || !clean {
			tagsCleaned++
		}
		it := importer.Item{Src: p.file.Path, Dst: p.dst, Tags: change.Result}
		if mode == importer.ModeHardlink && clean && importer.SameTags(p.file.Tags, change) {
			it.Tags, it.Link = nil, true
		}
		it.Replace = plan.mine[p.dst]
		items[i] = it
	}
	return items, tagsCleaned
}

// finishImport does what is left once the files are in place: lyrics, the
// album in the library and, for a move, the source.
func (s *Service) finishImport(ctx context.Context, j importJob, setup importSetup, downloadCover string, plan importPlan, written writtenImport) importOutcome {
	lyricsSaved := s.placeLyrics(j.ID, plan.files)
	placed := slices.Clone(plan.dsts)
	if plan.up != nil {
		s.finishUpgrade(ctx, j.ID, plan.up, written.backup, plan.dsts, plan.albumDir, placed, setup.cfg, downloadCover, written.sum)
	} else {
		s.finishAlbum(ctx, j.ID, plan.albumDir, placed, setup.cfg, downloadCover, written.sum)
	}
	if setup.mode == importer.ModeMove && lyricsSaved { // embedded lyrics that couldn't be saved stay in the source
		s.removeSource(ctx, setup.local, setup.mappedRoot, movedFiles(j, plan.files, downloadCover))
	}
	return importOutcome{done: true, albumDir: plan.albumDir, mode: setup.mode, summary: written.sum}
}

// placeLyrics puts the lyrics of the download next to the placed files. It
// reports false when lyrics embedded in a file couldn't be saved.
func (s *Service) placeLyrics(id int64, files []plannedFile) (embeddedSaved bool) {
	embeddedSaved = true
	for _, p := range files {
		if p.file.Lyrics != "" {
			if err := importer.CopyLyrics(p.file.Lyrics, p.dst, id); err != nil {
				s.log.Warn("could not copy the lyrics of the download", "file", filepath.Base(p.dst), "err", err)
			}
		}
		// Lyrics in the tags are removed from the file: they go to a .lrc file first.
		if _, err := importer.ExtractLyrics(p.file.Tags, p.dst, id); err != nil {
			s.log.Warn("could not save the embedded lyrics as a file", "file", filepath.Base(p.dst), "err", err)
			embeddedSaved = false
		}
	}
	return embeddedSaved
}

// movedFiles are the files of the download a move took over.
func movedFiles(j importJob, files []plannedFile, downloadCover string) []string {
	var used []string
	for _, p := range files {
		used = append(used, p.file.Path)
		// Of leftover items only the audio is removed; the rest goes to the trash.
		if p.file.Lyrics != "" && j.Files == nil {
			used = append(used, p.file.Lyrics)
		}
	}
	if downloadCover != "" && j.Files == nil {
		used = append(used, downloadCover)
	}
	return used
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

// stopBlocked ends an import that needs a decision before anything was compared.
func stopBlocked(rs ...Reason) *importOutcome { return (&ImportReport{}).stop(rs...) }

// stop ends an import that needs a decision: the reasons go into the report.
func (r *ImportReport) stop(rs ...Reason) *importOutcome {
	r.Reasons = append(r.Reasons, rs...)
	return &importOutcome{blocked: r}
}

// retryOutcome ends an import that is tried again later.
func retryOutcome(after time.Duration, code string) *importOutcome {
	return &importOutcome{retryAfter: after, errCode: code}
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

// inLibrary reports whether the library has the album already: by the
// release group, by the release, or by artist and title.
func (s *Service) inLibrary(ctx context.Context, group string, rel *musicbrainz.Release) (bool, error) {
	key := textnorm.Fold(musicbrainz.CreditName(rel.ArtistCredit)) + "\x1f" + textnorm.Fold(rel.Title)
	var hit bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM albums WHERE release_group_mbid = $1::uuid OR mbid = $2::uuid OR album_key = $3 OR album_key = 'mb:' || $2)`,
		group, rel.ID, key).Scan(&hit)
	return hit, err
}

var (
	errNoRelease  = errors.New("musicbrainz has no release of this album")
	errWrongGroup = errors.New("release of another album")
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
			return nil, errWrongGroup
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
			return nil, err
		}
	}
	var out []importer.Match
	perSig := map[string]int{}
	var lastErr error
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
			lastErr = err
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
			continue
		}
		m := importer.Evaluate(files, full)
		out = append(out, m)
		if m.Auto() && m.Confidence >= 0.95 && (lib.Tracks == 0 || len(m.Tracks) == lib.Tracks) {
			break // a perfect fit, the other editions can't do better
		}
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
func (s *Service) DiscardImport(ctx context.Context, id int64) error {
	d, ref, clientID, err := s.downloadRef(ctx, id)
	if err != nil {
		return err
	}
	if d.Status != DownloadImportBlocked {
		return ErrNotBlocked
	}
	if !s.downloadFailed(ctx, activeRef{id: d.ID, mbid: d.MBID, clientID: clientID, ref: ref, status: d.Status}, errDiscarded) {
		return ErrNotBlocked
	}
	s.removeDropped(ctx, []clientItem{{clientID, ref}})
	s.Kick()
	return nil
}

func formatLabel(code string) string {
	if code == "" {
		return ""
	}
	return release.Label(code)
}
