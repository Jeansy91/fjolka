package acquisition

// Leftovers are the music in the downloads folders that no download of
// Fjolka owns: old downloads, copies, rips. A scan (leftovers_scan.go) groups
// them, matches each group to a MusicBrainz release and compares it with the
// library; it never changes a file. Only an admin's call imports items or
// moves them to a trash inside the downloads folder (leftovers_apply.go).

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/edition"
	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/metadata"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/release"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

// Statuses of a leftover item.
const (
	LeftoverNew       = "new"
	LeftoverOpen      = "open"
	LeftoverQueued    = "queued"
	LeftoverImporting = "importing"
	LeftoverImported  = "imported"
	LeftoverTrashed   = "trashed"
	LeftoverIgnored   = "ignored"
)

// Verdicts of a leftover item.
const (
	VerdictFits      = "fits"
	VerdictBetter    = "better"
	VerdictDuplicate = "duplicate"
	VerdictUnsure    = "unsure"
	VerdictUnknown   = "unknown"
	VerdictInUse     = "in_use"
	// VerdictAudiobook: an audiobook or audio drama. Only an admin who chooses
	// the release in the dialog imports one.
	VerdictAudiobook = "audiobook"
)

// LeftoverTrashDir is the folder in a downloads folder that receives removed files.
const LeftoverTrashDir = ".fjolka-trash"

// LeftoverError is a refusal with a code the web app knows.
type LeftoverError string

func (e LeftoverError) Error() string {
	switch e {
	case ErrLeftoverBusy:
		return "a leftover job is running already"
	case ErrLeftoverOffline:
		return "online lookups are switched off"
	case ErrLeftoverNoDir:
		return "no downloads folder is configured"
	case ErrLeftoverNoDownloads:
		return "the downloads folder does not exist"
	case ErrLeftoverDownloadsReadOnly:
		return "the downloads folder is not writable"
	case ErrLeftoverLibraryReadOnly:
		return "the library folder is not writable"
	case ErrLeftoverNoLibrary:
		return "the library folder does not exist"
	case ErrLeftoverNothing:
		return "nothing to do"
	case ErrLeftoverChanged:
		return "the files changed, scan again"
	case ErrLeftoverInUse:
		return "the files are used by a download"
	case ErrLeftoverClient:
		return "a download client can't be reached"
	case ErrLeftoverTrashLink:
		return "the trash folder is a link or not a folder"
	}
	return string(e)
}

// Refusals.
const (
	ErrLeftoverBusy              LeftoverError = "busy"
	ErrLeftoverOffline           LeftoverError = "offline"
	ErrLeftoverNoDir             LeftoverError = "no_downloads_dir"
	ErrLeftoverNoDownloads       LeftoverError = "downloads_not_found"
	ErrLeftoverDownloadsReadOnly LeftoverError = "downloads_not_writable"
	ErrLeftoverLibraryReadOnly   LeftoverError = "library_not_writable"
	ErrLeftoverNoLibrary         LeftoverError = "library_not_found"
	ErrLeftoverNothing           LeftoverError = "nothing_to_do"
	ErrLeftoverChanged           LeftoverError = "changed"
	ErrLeftoverInUse             LeftoverError = "in_use"
	ErrLeftoverClient            LeftoverError = "client_unreachable"
	ErrLeftoverTrashLink         LeftoverError = "trash_is_link"
)

// Error codes of items besides the refusals above and the retry codes of import.go.
const (
	errInterrupted = "interrupted"
	errNotCovered  = "not_covered"
	errMoveFailed  = "move_failed"
	errExists      = "exists"
)

const (
	leftoverQuiet = 10 * time.Minute
	leftoverRetry = 30 * time.Second
	// leftoverRetryMax caps the pause, which doubles while lookups fail.
	leftoverRetryMax = 15 * time.Minute
	// leftoverTries is how often a lookup is tried while others succeed.
	leftoverTries = 4
	// leftoverGiveUp without a single successful lookup pauses the scan.
	leftoverGiveUp = 24 * time.Hour
)

// leftoverState is what the service keeps in memory for leftovers.
type leftoverState struct {
	// mu serializes changes of rows and files: the scan's updates, trash,
	// restore, match, ignore. An import doesn't hold it, its item is claimed.
	mu sync.Mutex

	// scanMu guards cancel and done of the running scan.
	scanMu sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	// stopped is set when an admin stops the running scan; without it, a
	// cancelled scan is one the server's shutdown interrupted.
	stopped *atomic.Bool

	// use is the last answer about files in use, shared by one batch of imports.
	useMu sync.Mutex
	use   *leftoverUse
	useAt time.Time

	// quiet and retry are for tests: 0 means the default, negative none.
	quiet, retry time.Duration
	// wait replaces the pause after a failed lookup in tests.
	wait func(context.Context, time.Duration) error
}

func orDefault(d, def time.Duration) time.Duration {
	switch {
	case d == 0:
		return def
	case d < 0:
		return 0
	}
	return d
}

// leftoverFile is a file of an item as the scan saw it.
type leftoverFile struct {
	// Path is below the root, with "/".
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

// leftoverRow is one row of leftover_items.
type leftoverRow struct {
	ID               int64
	Root, Dir, Key   string
	Files            []leftoverFile
	Sig              string
	FileCount        int
	Size, DurationMS int64
	Format           string
	// BestFormat is the best quality of one file, "" when a file's is unknown.
	BestFormat                        string
	Unreadable                        int
	Artist, Album                     string
	Year                              int
	Status, Verdict                   string
	LookedUp                          bool
	Group, Release                    string
	MatchArtist, MatchAlbum, MatchDay string
	Auto                              bool
	Pairs                             int
	Quality                           float64
	Report                            ImportReport
	LibraryAlbum                      *int64
	LibraryTracks                     int
	LibraryFormat                     string
	Error, ErrorDetail                string
	ImportDir                         string
	Placed                            []string
	Tracked                           bool
	Written                           map[string][]fileID
	Complete                          bool
	Trash                             []leftoverFile
	UpdatedAt                         time.Time
}

const leftoverCols = `id, root, dir, item_key, files, sig, file_count, size, duration_ms, format, best_format, unreadable, artist, album, year, status, verdict,
	looked_up, coalesce(release_group_mbid::text, ''), coalesce(release_mbid::text, ''), match_artist, match_album, match_date, auto, pairs, quality,
	report, library_album_id, library_tracks, library_format, error, error_detail, import_dir, summary, trash_files, updated_at`

func scanLeftover(row pgx.Row, extra ...any) (*leftoverRow, error) {
	r := &leftoverRow{}
	var files, report, summary, trash []byte
	err := row.Scan(append([]any{&r.ID, &r.Root, &r.Dir, &r.Key, &files, &r.Sig, &r.FileCount, &r.Size, &r.DurationMS, &r.Format, &r.BestFormat, &r.Unreadable,
		&r.Artist, &r.Album, &r.Year, &r.Status, &r.Verdict, &r.LookedUp, &r.Group, &r.Release, &r.MatchArtist, &r.MatchAlbum, &r.MatchDay,
		&r.Auto, &r.Pairs, &r.Quality, &report, &r.LibraryAlbum, &r.LibraryTracks, &r.LibraryFormat, &r.Error, &r.ErrorDetail,
		&r.ImportDir, &summary, &trash, &r.UpdatedAt}, extra...)...)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(files, &r.Files); err != nil {
		return nil, err
	}
	if len(report) > 0 {
		_ = json.Unmarshal(report, &r.Report)
	}
	if len(summary) > 0 {
		var sum ImportSummary
		if json.Unmarshal(summary, &sum) == nil {
			r.Placed, r.Tracked, r.Written, r.Complete = sum.Placed, sum.Tracked, sum.Written, sum.Complete
		}
	}
	if len(trash) > 0 {
		if err := json.Unmarshal(trash, &r.Trash); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (s *Service) leftover(ctx context.Context, id int64) (*leftoverRow, error) {
	r, err := scanLeftover(s.pool.QueryRow(ctx, `SELECT `+leftoverCols+` FROM leftover_items WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

// abs are the absolute paths of the item's files.
func (r *leftoverRow) abs() []string {
	out := make([]string, len(r.Files))
	for i, f := range r.Files {
		out[i] = filepath.Join(r.Root, filepath.FromSlash(f.Path))
	}
	return out
}

func (r *leftoverRow) group() importer.Group {
	return importer.Group{Root: r.Root, Dir: r.Dir, Files: r.abs()}
}

// ---- folders -----------------------------------------------------------------

// leftoverRoots are the downloads folders that exist, resolved, without
// duplicates and without those that are the library or inside it.
func (s *Service) leftoverRoots() []string {
	lib := s.resolvedLibrary()
	var out []string
	seen := map[string]bool{}
	for _, d := range s.downloadsDirs {
		r, err := resolvePath(d)
		if err != nil || seen[r] {
			continue
		}
		seen[r] = true
		if fi, err := os.Stat(r); err != nil || !fi.IsDir() {
			continue
		}
		if lib != "" && (importer.Under(lib, r) || sameFolder(lib, r)) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func sameFolder(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

func (s *Service) resolvedLibrary() string {
	if s.libraryDir == "" {
		return ""
	}
	r, err := resolvePath(s.libraryDir)
	if err != nil {
		return s.libraryDir
	}
	return r
}

func (s *Service) leftoverRootsWritable() error {
	if len(s.downloadsDirs) == 0 {
		return ErrLeftoverNoDir
	}
	roots := s.leftoverRoots()
	if len(roots) == 0 {
		return ErrLeftoverNoDownloads
	}
	for _, r := range roots {
		if importer.CheckWritable(r) != nil {
			return ErrLeftoverDownloadsReadOnly
		}
	}
	return nil
}

func (s *Service) leftoverLibraryWritable() error {
	if s.libraryDir == "" {
		return ErrLeftoverNoLibrary
	}
	switch err := importer.CheckWritable(s.libraryDir); {
	case errors.Is(err, importer.ErrNoLibrary):
		return ErrLeftoverNoLibrary
	case err != nil:
		return ErrLeftoverLibraryReadOnly
	}
	return nil
}

// leftoverWritable is what has to hold before anything is moved.
func (s *Service) leftoverWritable() error {
	if err := s.leftoverRootsWritable(); err != nil {
		return err
	}
	return s.leftoverLibraryWritable()
}

// ---- classification ----------------------------------------------------------

type libraryMatch struct {
	tracks []oldTrack
	paths  []string
	album  int64
	count  int
	format string
	// unknownFormat: a file of a format without a place in the quality order.
	unknownFormat bool
	clean         bool
	// conflict: matched by artist and title, but of another release group.
	conflict bool
	// loose are titles of tracks matched by artist and title only.
	loose []string
	// unresolved: an album found by its name only, one without a release group
	// that planUpgrade and inLibrary don't see.
	unresolved bool
}

// namedAlbums are the albums without a release group whose artist and title,
// with or without the edition in brackets, are those of the match: albums
// tagged with a release the matcher hasn't resolved yet.
func (s *Service) namedAlbums(ctx context.Context, artist, album string) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT a.id, a.title, ar.name, coalesce(m.name, ''), coalesce(m.alt_keys, '')
		  FROM albums a JOIN artists ar ON ar.id = coalesce(a.credited_artist_id, a.artist_id)
		  JOIN artists m ON m.id = a.artist_id
		 WHERE a.release_group_mbid IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	wantArtist, wantTitles := textnorm.Fold(artist), titleKeys(album)
	ids := []int64{}
	for rows.Next() {
		var id int64
		var title, name, main, others string
		if err := rows.Scan(&id, &title, &name, &main, &others); err != nil {
			return nil, err
		}
		// Under any of the artist's names.
		names := append(strings.Split(others, "\n"), textnorm.Fold(name), textnorm.Fold(main))
		if slices.Contains(names, wantArtist) && slices.ContainsFunc(titleKeys(title), func(k string) bool { return slices.Contains(wantTitles, k) }) {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

// leftoverLibrary finds what the library has of a matched release, by the
// same rules as planUpgrade, and in addition by name (namedAlbums).
func (s *Service) leftoverLibrary(ctx context.Context, group, releaseID, artist, album string) (libraryMatch, error) {
	var out libraryMatch
	key := textnorm.Fold(artist) + "\x1f" + textnorm.Fold(album)
	named, err := s.namedAlbums(ctx, artist, album)
	if err != nil {
		return out, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.album_id, t.path, coalesce(t.disc_no, 0), coalesce(t.track_no, 0), t.title,
		       t.format, coalesce(t.codec, ''), coalesce(t.bitrate, 0), coalesce(t.bit_depth, 0),
		       a.title, ar.name, coalesce(a.release_group_mbid::text, ''),
		       (a.release_group_mbid = $1::uuid OR a.mbid = $2::uuid OR a.album_key = $3 OR a.album_key = 'mb:' || $2) IS TRUE
		  FROM tracks t JOIN albums a ON a.id = t.album_id JOIN artists ar ON ar.id = coalesce(a.credited_artist_id, a.artist_id)
		 WHERE a.release_group_mbid = $1::uuid OR a.mbid = $2::uuid OR a.album_key = $3 OR a.album_key = 'mb:' || $2 OR a.id = ANY($4)
		 ORDER BY t.id`, group, releaseID, key, named)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var groups []fileGroup
	size := map[int64]int{}
	for rows.Next() {
		var o oldTrack
		var g fileGroup
		var albumTitle, artistName, rg string
		var known bool
		if err := rows.Scan(&o.ID, &o.AlbumID, &o.Path, &o.Disc, &o.Track, &o.Title, &g.Ext, &g.Codec, &g.Bitrate, &g.BitDepth,
			&albumTitle, &artistName, &rg, &known); err != nil {
			return out, err
		}
		out.unresolved = out.unresolved || !known
		out.tracks = append(out.tracks, o)
		out.paths = append(out.paths, o.Path)
		groups = append(groups, g)
		if release.FormatOf(g.Ext, g.Codec, g.Bitrate, g.BitDepth) == "" {
			out.unknownFormat = true
		}
		if edition.OfAlbumTitle(albumTitle, artistName) == edition.Clean {
			out.clean = true
		}
		switch {
		case rg == "":
			out.loose = append(out.loose, o.Title)
		case !strings.EqualFold(rg, group):
			out.conflict = true
		}
		size[o.AlbumID]++
		if out.album == 0 || size[o.AlbumID] > size[out.album] {
			out.album = o.AlbumID
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	out.count, _ = distinctTracks(out.tracks)
	out.format = worstFormat(groups)
	return out, nil
}

var reBracketEnd = regexp.MustCompile(`\s*[(\[][^)\]]*[)\]]\s*$`)

func titleKeys(title string) []string {
	out := []string{textnorm.Fold(title)}
	if t := strings.TrimSpace(reBracketEnd.ReplaceAllString(title, "")); t != "" && t != title {
		out = append(out, textnorm.Fold(t))
	}
	return out
}

// titlesCover reports whether every wanted title is among those there are.
func titlesCover(have, want []string) bool {
	set := map[string]bool{}
	for _, t := range have {
		for _, k := range titleKeys(t) {
			set[k] = true
		}
	}
	for _, t := range want {
		found := false
		for _, k := range titleKeys(t) {
			found = found || set[k]
		}
		if !found {
			return false
		}
	}
	return true
}

func bestCandidate(rep ImportReport) *ImportCandidate {
	for i := range rep.Candidates {
		if rep.Candidates[i].Best {
			return &rep.Candidates[i]
		}
	}
	return nil
}

// matchedTitles are the release's titles of the tracks a file was matched to.
func matchedTitles(c *ImportCandidate) []string {
	var out []string
	for _, row := range c.Rows {
		if row.File != "" && row.Title != "" {
			out = append(out, row.Title)
		}
	}
	return out
}

type classification struct {
	verdict string
	lib     libraryMatch
}

// classify compares a looked up item with the library as it is now.
func (s *Service) classify(ctx context.Context, r *leftoverRow) (classification, error) {
	c, err := s.compareLibrary(ctx, r)
	// What may be an audiobook must not be sorted in without a look.
	if r.Report.Audiobook == nil && (c.verdict == VerdictFits || c.verdict == VerdictBetter) {
		c.verdict = VerdictUnsure
	}
	return c, err
}

// spoken reports whether a release is an audiobook or an audio drama.
func spoken(rel *musicbrainz.Release) bool {
	return slices.ContainsFunc(rel.ReleaseGroup.SecondaryTypes, func(t string) bool {
		return strings.EqualFold(t, "Audiobook") || strings.EqualFold(t, "Audio drama")
	})
}

// untyped reports whether a match doesn't say yet if it is an audiobook.
func (r *leftoverRow) untyped() bool {
	return (r.Status == LeftoverOpen || r.Status == LeftoverIgnored) && r.Release != "" && r.Report.Audiobook == nil
}

// learnType asks MusicBrainz once what a match from before audiobooks were
// told apart is, and records it. With reclassify the verdict follows.
func (s *Service) learnType(ctx context.Context, r *leftoverRow, reclassify bool) error {
	rel, err := s.mb.Release(ctx, r.Release)
	if errors.Is(err, musicbrainz.ErrNotFound) {
		return nil // stays untyped: never fits
	}
	if err != nil {
		return err
	}
	s.leftovers.mu.Lock()
	defer s.leftovers.mu.Unlock()
	now, err := s.leftover(ctx, r.ID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil || !now.untyped() || now.Release != r.Release {
		return err
	}
	audio := spoken(rel)
	now.Report.Audiobook = &audio
	if reclassify && now.Verdict != VerdictInUse {
		c, err := s.classify(ctx, now)
		if err != nil {
			return err
		}
		now.apply(c)
	}
	return s.saveClass(ctx, now)
}

// compareLibrary is the verdict by what the library has.
func (s *Service) compareLibrary(ctx context.Context, r *leftoverRow) (classification, error) {
	best := bestCandidate(r.Report)
	if r.Release == "" || best == nil {
		return classification{verdict: VerdictUnknown}, nil
	}
	lib, err := s.leftoverLibrary(ctx, r.Group, r.Release, r.MatchArtist, r.MatchAlbum)
	if err != nil {
		return classification{}, err
	}
	out := classification{verdict: VerdictUnsure, lib: lib}
	if a := r.Report.Audiobook; a != nil && *a {
		out.verdict = VerdictAudiobook
		return out, nil
	}
	// Found by a rough name and not checked by lengths: an admin looks.
	if r.Unreadable > 0 || slices.ContainsFunc(r.Report.Reasons, func(x Reason) bool { return x.Code == ReasonNoLengths }) {
		return out, nil
	}
	if len(lib.tracks) == 0 {
		if r.Auto {
			out.verdict = VerdictFits
		}
		return out, nil
	}
	if lib.conflict || best.Extra != 0 || r.Pairs != r.FileCount || r.Quality < importer.Confident {
		return out, nil
	}
	titles := make([]string, len(lib.tracks))
	for i, t := range lib.tracks {
		titles[i] = t.Title
	}
	matched := matchedTitles(best)
	explicit := edition.OfTitle(filepath.Base(r.Dir)+" "+r.Album, r.MatchAlbum+" "+r.MatchArtist) == edition.Explicit
	better := release.Better(r.Format, lib.format)
	swapClean := lib.clean && explicit
	switch {
	// An upgrade wouldn't find the files of an album known by its name only.
	case !lib.unresolved && r.Auto && r.Pairs >= lib.count && !lib.unknownFormat && titlesCover(matched, lib.loose) &&
		(better || (swapClean && r.Format != "" && !release.Better(lib.format, r.Format))):
		out.verdict = VerdictBetter
	// Covered: every track of the item is in the library, and no file is better
	// than what the library has.
	case r.Format != "" && r.BestFormat != "" && !release.Better(r.BestFormat, lib.format) &&
		len(matched) == r.Pairs && lib.count >= r.Pairs && titlesCover(titles, matched) && !swapClean:
		out.verdict = VerdictDuplicate
	}
	return out, nil
}

// apply stores the classification in the row (not in the database).
func (r *leftoverRow) apply(c classification) {
	r.Verdict = c.verdict
	r.LibraryAlbum, r.LibraryTracks, r.LibraryFormat = nil, 0, ""
	reasons := []Reason{}
	for _, x := range r.Report.Reasons {
		if x.Code != ReasonInLibrary {
			reasons = append(reasons, x)
		}
	}
	if len(c.lib.tracks) > 0 {
		id := c.lib.album
		r.LibraryAlbum, r.LibraryTracks, r.LibraryFormat = &id, c.lib.count, c.lib.format
		if c.verdict == VerdictUnsure || c.lib.unresolved {
			reasons = append(reasons, Reason{Code: ReasonInLibrary})
		}
	}
	r.Report.Reasons = reasons
}

// saveClass writes verdict, library and report of a row.
func (s *Service) saveClass(ctx context.Context, r *leftoverRow) error {
	rep, err := json.Marshal(r.Report)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE leftover_items SET verdict = $2, library_album_id = $3, library_tracks = $4, library_format = $5, report = $6, updated_at = $7
		 WHERE id = $1`, r.ID, r.Verdict, r.LibraryAlbum, r.LibraryTracks, r.LibraryFormat, rep, s.now())
	return err
}

// ---- reading -----------------------------------------------------------------

// LeftoverCount is the number of items of one view and their bytes.
type LeftoverCount struct {
	N     int   `json:"n"`
	Bytes int64 `json:"bytes"`
}

// LeftoverScan is the state of the scan.
type LeftoverScan struct {
	Status string `json:"status"`
	Phase  string `json:"phase"`
	Done   int    `json:"done"`
	Total  int    `json:"total"`
	Busy   int    `json:"busy"`
	// BadNames counts folders left out because of names that aren't valid UTF-8.
	BadNames   int        `json:"badNames"`
	Error      string     `json:"error"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
}

// LeftoverOverview is what GET /api/leftovers answers.
type LeftoverOverview struct {
	Dirs        []string                 `json:"dirs"`
	State       string                   `json:"state"`
	Scan        *LeftoverScan            `json:"scan"`
	ClientsDown []string                 `json:"clientsDown"`
	Counts      map[string]LeftoverCount `json:"counts"`
	Trash       struct {
		// Items are the trashed items; Files and Bytes are all files in the
		// trash, also the side files of imported albums.
		Items int   `json:"items"`
		Files int   `json:"files"`
		Bytes int64 `json:"bytes"`
	} `json:"trash"`
}

// Leftovers is the overview of the leftovers.
func (s *Service) Leftovers(ctx context.Context) (LeftoverOverview, error) {
	o := LeftoverOverview{Dirs: append([]string{}, s.downloadsDirs...), State: "ok", ClientsDown: []string{}, Counts: map[string]LeftoverCount{}}
	var refusal LeftoverError
	if errors.As(s.leftoverWritable(), &refusal) {
		o.State = string(refusal)
	} else if !s.online || s.mb == nil {
		o.State = string(ErrLeftoverOffline)
	}
	for _, k := range []string{VerdictFits, VerdictBetter, VerdictDuplicate, VerdictUnsure, VerdictUnknown, VerdictAudiobook, VerdictInUse, LeftoverIgnored, LeftoverQueued, LeftoverImported} {
		o.Counts[k] = LeftoverCount{}
	}
	var sc LeftoverScan
	err := s.pool.QueryRow(ctx, `SELECT status, phase, done, total, busy, bad_names, error, started_at, finished_at, clients_down FROM leftover_scan WHERE id = 1`).
		Scan(&sc.Status, &sc.Phase, &sc.Done, &sc.Total, &sc.Busy, &sc.BadNames, &sc.Error, &sc.StartedAt, &sc.FinishedAt, &o.ClientsDown)
	switch {
	case err == nil:
		o.Scan = &sc
	case !errors.Is(err, pgx.ErrNoRows):
		return o, err
	}
	rows, err := s.pool.Query(ctx, `SELECT status, verdict, count(*), coalesce(sum(size), 0)::bigint FROM leftover_items GROUP BY status, verdict`)
	if err != nil {
		return o, err
	}
	defer rows.Close()
	for rows.Next() {
		var status, verdict string
		var c LeftoverCount
		if err := rows.Scan(&status, &verdict, &c.N, &c.Bytes); err != nil {
			return o, err
		}
		key := ""
		switch status {
		case LeftoverOpen:
			key = verdict
		case LeftoverQueued, LeftoverImporting:
			key = LeftoverQueued
		case LeftoverIgnored, LeftoverImported:
			key = status
		case LeftoverTrashed:
			o.Trash.Items += c.N
		}
		if key != "" {
			sum := o.Counts[key]
			o.Counts[key] = LeftoverCount{N: sum.N + c.N, Bytes: sum.Bytes + c.Bytes}
		}
	}
	if err := rows.Err(); err != nil {
		return o, err
	}
	err = s.pool.QueryRow(ctx, `
		SELECT count(*), coalesce(sum((f->>'size')::bigint), 0)::bigint
		  FROM leftover_items, jsonb_array_elements(trash_files) f WHERE status IN ('trashed', 'imported') AND trash_files IS NOT NULL`).
		Scan(&o.Trash.Files, &o.Trash.Bytes)
	return o, err
}

// LeftoverMatch is the release an item was matched to.
type LeftoverMatch struct {
	Release      string  `json:"release"`
	ReleaseGroup string  `json:"releaseGroup"`
	Artist       string  `json:"artist"`
	Album        string  `json:"album"`
	Date         string  `json:"date"`
	Confidence   float64 `json:"confidence"`
	Tracks       int     `json:"tracks"`
	Missing      int     `json:"missing"`
	Extra        int     `json:"extra"`
}

// LeftoverLibrary is what the library has of the matched album.
type LeftoverLibrary struct {
	AlbumID     int64  `json:"albumId"`
	Tracks      int    `json:"tracks"`
	Format      string `json:"format"`
	FormatLabel string `json:"formatLabel"`
}

// LeftoverItem is an item as the web app shows it.
type LeftoverItem struct {
	ID int64 `json:"id"`
	// Dir is below the root, "" for loose files.
	Dir         string           `json:"dir"`
	Root        string           `json:"root"`
	Artist      string           `json:"artist"`
	Album       string           `json:"album"`
	Year        int              `json:"year"`
	Files       int              `json:"files"`
	Size        int64            `json:"size"`
	DurationMS  int64            `json:"durationMs"`
	Format      string           `json:"format"`
	FormatLabel string           `json:"formatLabel"`
	Status      string           `json:"status"`
	Verdict     string           `json:"verdict"`
	Match       *LeftoverMatch   `json:"match"`
	Library     *LeftoverLibrary `json:"library"`
	Reasons     []Reason         `json:"reasons"`
	Error       string           `json:"error"`
	ErrorDetail string           `json:"errorDetail"`
	UpdatedAt   time.Time        `json:"updatedAt"`
}

// LeftoverDetail is an item with its comparison.
type LeftoverDetail struct {
	LeftoverItem
	Report    ImportReport `json:"report"`
	FileNames []string     `json:"fileNames"`
}

func relSlash(base, p string) string {
	rel, err := filepath.Rel(base, p)
	if err != nil || rel == "." {
		return ""
	}
	return filepath.ToSlash(rel)
}

func (r *leftoverRow) item() LeftoverItem {
	it := LeftoverItem{
		ID: r.ID, Dir: relSlash(r.Root, r.Dir), Root: r.Root, Artist: r.Artist, Album: r.Album, Year: r.Year, Files: r.FileCount, Size: r.Size,
		DurationMS: r.DurationMS, Format: r.Format, FormatLabel: formatLabel(r.Format), Status: r.Status, Verdict: r.Verdict,
		Reasons: r.Report.Reasons, Error: r.Error, ErrorDetail: r.ErrorDetail, UpdatedAt: r.UpdatedAt,
	}
	if it.Reasons == nil {
		it.Reasons = []Reason{}
	}
	if c := bestCandidate(r.Report); c != nil && r.Release != "" {
		it.Match = &LeftoverMatch{
			Release: r.Release, ReleaseGroup: r.Group, Artist: r.MatchArtist, Album: r.MatchAlbum, Date: r.MatchDay,
			Confidence: c.Confidence, Tracks: c.Tracks, Missing: c.Missing, Extra: c.Extra,
		}
	}
	if r.LibraryAlbum != nil {
		it.Library = &LeftoverLibrary{AlbumID: *r.LibraryAlbum, Tracks: r.LibraryTracks, Format: r.LibraryFormat, FormatLabel: formatLabel(r.LibraryFormat)}
	}
	return it
}

// leftoverView is the condition of a view of the list.
func leftoverView(view string) (string, bool) {
	switch view {
	case VerdictFits, VerdictBetter, VerdictDuplicate, VerdictUnsure, VerdictUnknown, VerdictAudiobook, VerdictInUse:
		return `status = 'open' AND verdict = '` + view + `'`, true
	case LeftoverIgnored, LeftoverImported:
		return `status = '` + view + `'`, true
	case LeftoverQueued:
		return `status IN ('queued', 'importing')`, true
	case "trash":
		return `status = 'trashed'`, true
	}
	return "", false
}

// LeftoverItems lists the items of a view, sorted by artist and album.
func (s *Service) LeftoverItems(ctx context.Context, view string, offset, limit int) ([]LeftoverItem, int, error) {
	cond, ok := leftoverView(view)
	if !ok {
		return nil, 0, ErrBadFilter
	}
	if limit <= 0 {
		limit = 50
	}
	limit, offset = min(limit, 500), max(offset, 0)
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM leftover_items WHERE `+cond).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+leftoverCols+` FROM leftover_items WHERE `+cond+`
		 ORDER BY lower(artist), lower(album), id LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []LeftoverItem{}
	for rows.Next() {
		r, err := scanLeftover(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, r.item())
	}
	return out, total, rows.Err()
}

// LeftoverDetailOf is one item with its comparison and file names.
func (s *Service) LeftoverDetailOf(ctx context.Context, id int64) (LeftoverDetail, error) {
	r, err := s.leftover(ctx, id)
	if err != nil {
		return LeftoverDetail{}, err
	}
	d := LeftoverDetail{LeftoverItem: r.item(), Report: r.Report, FileNames: []string{}}
	d.Report.Reasons = d.Reasons
	for _, p := range r.abs() {
		d.FileNames = append(d.FileNames, relSlash(r.Dir, p))
	}
	return d, nil
}

// ---- choosing a release ------------------------------------------------------

// LeftoverRelease is a search result.
type LeftoverRelease struct {
	MBID           string `json:"mbid"`
	Title          string `json:"title"`
	Artist         string `json:"artist"`
	Date           string `json:"date"`
	Country        string `json:"country"`
	Format         string `json:"format"`
	Tracks         int    `json:"tracks"`
	Disambiguation string `json:"disambiguation"`
}

var reReleaseID = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)

// SearchLeftover looks for releases an item could be: q is free text or the ID
// or link of a release; empty searches the artist and album of the item.
func (s *Service) SearchLeftover(ctx context.Context, id int64, q string) ([]LeftoverRelease, error) {
	r, err := s.leftover(ctx, id)
	if err != nil {
		return nil, err
	}
	if !s.online || s.mb == nil {
		return nil, ErrLeftoverOffline
	}
	q = strings.TrimSpace(q)
	var found []musicbrainz.Release
	if mbid := reReleaseID.FindString(q); mbid != "" {
		rel, err := s.mb.Release(ctx, strings.ToLower(mbid))
		switch {
		case errors.Is(err, musicbrainz.ErrNotFound):
		case err != nil:
			return nil, ErrUnavailable
		default:
			found = []musicbrainz.Release{*rel}
		}
	} else if found, err = s.searchFreely(ctx, r, q); err != nil {
		return nil, ErrUnavailable
	}
	out := []LeftoverRelease{}
	for _, rel := range found {
		x := LeftoverRelease{
			MBID: rel.ID, Title: rel.Title, Artist: musicbrainz.CreditName(rel.ArtistCredit), Date: rel.Date, Country: rel.Country,
			Tracks: rel.Tracks(), Disambiguation: rel.Disambiguation,
		}
		if len(rel.Media) > 0 {
			x.Format = rel.Media[0].Format
		}
		out = append(out, x)
	}
	return out, nil
}

// minSearchScore keeps the far-off results of an any-word search out; scores
// are relative to the best one.
const minSearchScore = 50

// searchFreely searches for q, or for the artist and album of the item when q
// is empty. When every word has to match and nothing does, the item's artist
// (if q names it) with any of the other words is tried, then any word at all.
func (s *Service) searchFreely(ctx context.Context, r *leftoverRow, q string) ([]musicbrainz.Release, error) {
	query := ""
	if q != "" {
		query = SearchQuery(q, "release", "artist")
	} else if r.Album != "" {
		query = "release:" + musicbrainz.Quote(r.Album)
		if r.Artist != "" {
			query += " AND artist:" + musicbrainz.Quote(r.Artist)
		}
		q = strings.TrimSpace(r.Artist + " " + r.Album)
	}
	if query == "" {
		return nil, nil
	}
	found, err := s.mb.SearchReleases(ctx, query, 25)
	if err != nil || len(found) > 0 {
		return found, err
	}
	if a := r.Artist; a != "" && !metadata.IsUnknown(a) && !metadata.IsVarious(a) && len(q) > len(a) && strings.EqualFold(q[:len(a)], a) {
		if query = metadata.LooseQuery(q[len(a):], a); query != "" {
			if found, err = s.mb.SearchReleases(ctx, query, 25); err != nil || len(found) > 0 {
				return found, err
			}
		}
	}
	words := metadata.LooseQuery(q, "")
	if words == "" {
		return nil, nil
	}
	group := strings.TrimPrefix(words, "release:")
	if found, err = s.mb.SearchReleases(ctx, words+" OR artist:"+group, 25); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(found, func(x musicbrainz.Release) bool { return x.Score < minSearchScore }), nil
}

// MatchLeftover compares the files of an item with the release an admin chose.
func (s *Service) MatchLeftover(ctx context.Context, id int64, releaseID string) (LeftoverDetail, error) {
	releaseID, err := NormalizeID(reReleaseID.FindString(releaseID))
	if err != nil {
		return LeftoverDetail{}, err
	}
	if !s.online || s.mb == nil {
		return LeftoverDetail{}, ErrLeftoverOffline
	}
	rel, err := s.mb.Release(ctx, releaseID)
	if errors.Is(err, musicbrainz.ErrNotFound) {
		return LeftoverDetail{}, ErrNotFound
	}
	if err != nil {
		return LeftoverDetail{}, ErrUnavailable
	}
	s.leftovers.mu.Lock()
	defer s.leftovers.mu.Unlock()
	r, err := s.leftover(ctx, id)
	if err != nil {
		return LeftoverDetail{}, err
	}
	switch r.Status {
	case LeftoverNew, LeftoverOpen, LeftoverIgnored:
	default:
		return LeftoverDetail{}, ErrLeftoverBusy
	}
	if !unchanged(r) {
		return LeftoverDetail{}, ErrLeftoverChanged
	}
	src, err := importer.ScanFiles(r.Dir, r.abs())
	if err != nil || len(src.Files) == 0 {
		return LeftoverDetail{}, ErrLeftoverChanged
	}
	// Another release: what an earlier import was about to write doesn't count.
	if r.Release != rel.ID {
		r.ImportDir = ""
	}
	r.setMatches([]importer.Match{importer.Evaluate(src.Files, rel)}, src)
	if r.Status == LeftoverNew {
		r.Status = LeftoverOpen
	}
	verdict := r.Verdict
	if err := s.saveMatch(ctx, r); err != nil {
		return LeftoverDetail{}, err
	}
	if verdict == VerdictInUse {
		r.Verdict = VerdictInUse
		if err := s.saveClass(ctx, r); err != nil {
			return LeftoverDetail{}, err
		}
	}
	return s.LeftoverDetailOf(ctx, id)
}

// IgnoreLeftovers hides items, or shows them again.
func (s *Service) IgnoreLeftovers(ctx context.Context, ids []int64, ignore bool) error {
	s.leftovers.mu.Lock()
	defer s.leftovers.mu.Unlock()
	q := `UPDATE leftover_items SET status = 'ignored', error = '', error_detail = '', updated_at = $2 WHERE id = ANY($1) AND status IN ('new', 'open')`
	if !ignore {
		// A match that doesn't say if it is an audiobook doesn't come back as fitting.
		q = `UPDATE leftover_items SET status = CASE WHEN looked_up OR verdict = 'in_use' THEN 'open' ELSE 'new' END, updated_at = $2,
		       verdict = CASE WHEN verdict IN ('fits', 'better') AND (report ? 'audiobook') IS NOT TRUE THEN 'unsure' ELSE verdict END
		       WHERE id = ANY($1) AND status = 'ignored'`
	}
	_, err := s.pool.Exec(ctx, q, ids, s.now())
	return err
}
