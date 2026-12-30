// Package covercheck looks at the current cover of every album and flags the
// ones that are not clean, for an admin to review. It never changes a cover or
// a file; fixing is up to the admin, with the cover picker or the retouch
// feature.
package covercheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/coverfile"
	"github.com/jeansy91/fjolka/internal/job"
	"github.com/jeansy91/fjolka/internal/retouch"
	"github.com/jeansy91/fjolka/internal/settings"
)

var (
	// ErrRunning is returned when a run is requested while one is active.
	ErrRunning = errors.New("cover check already running")
	// ErrNoAlbum means the album doesn't exist.
	ErrNoAlbum = errors.New("album not found")
	// ErrNoCover means the album has no cover to check.
	ErrNoCover = errors.New("album has no cover")
	// ErrNotChecked means the album's current cover has not been checked yet.
	ErrNotChecked = errors.New("the cover has not been checked yet")
	// ErrNothingToIgnore means the album has no flagged cover to ignore.
	ErrNothingToIgnore = errors.New("nothing to ignore: the cover is not flagged")
	// ErrBadMinSize means the minimum size is out of range.
	ErrBadMinSize = errors.New("minSize must be between 200 and 3000")
)

const (
	// checkerVersion is stored with every result. Raising it (when the checks
	// change) makes the job check all covers again.
	checkerVersion = 1

	batchSize = 50
	// scanBatch is how many albums one query reads while looking for due ones.
	scanBatch = 500
	// retryFailedAfter is when a failed check is tried again.
	retryFailedAfter = 24 * time.Hour
	// maxPAFailures stops asking the retouch service for the rest of a run after
	// this many failures in a row.
	maxPAFailures = 3

	// SettingMinSize is the settings key of the minimum cover size.
	SettingMinSize = "covercheck.min_size"
	// DefaultMinSize is the shorter side in pixels below which a cover is low resolution.
	DefaultMinSize = 500
	// MinMinSize and MaxMinSize bound the setting.
	MinMinSize = 200
	MaxMinSize = 3000
)

// Statuses of a check result.
const (
	StatusOK      = "ok"
	StatusFlagged = "flagged"
	StatusIgnored = "ignored"
	StatusFailed  = "failed"
)

// Options configure a Service.
type Options struct {
	Pool *pgxpool.Pool
	// Settings stores the minimum size; without it New uses the pool.
	Settings *settings.Store
	// Retouch finds Parental Advisory logos; nil or unconfigured means the
	// check only reads what the retouch job found before.
	Retouch *retouch.Service
	// Dir is the artwork cache directory, MusicDir the library root.
	Dir      string
	MusicDir string
	Log      *slog.Logger
}

// Service checks covers and keeps the review queue.
type Service struct {
	pool     *pgxpool.Pool
	settings *settings.Store
	retouch  *retouch.Service
	covers   coverfile.Locator
	log      *slog.Logger

	runner job.Runner
	mu     sync.Mutex
	st     Progress

	processed, queued, flagged, failed atomic.Int64
	current                            atomic.Value
	// paFails counts failures of the retouch service in a row.
	paFails atomic.Int32
}

// New creates the service.
func New(o Options) *Service {
	musicDir := o.MusicDir
	if abs, err := filepath.Abs(musicDir); err == nil && musicDir != "" {
		musicDir = abs
	}
	s := &Service{
		pool: o.Pool, settings: o.Settings, retouch: o.Retouch, log: o.Log,
		covers: coverfile.Locator{CacheDir: o.Dir, MusicDir: musicDir},
	}
	if s.settings == nil && o.Pool != nil {
		s.settings = settings.New(o.Pool)
	}
	s.current.Store("")
	return s
}

// MinSize returns the shorter side in pixels below which a cover is low resolution.
func (s *Service) MinSize(ctx context.Context) (int, error) {
	if s.settings == nil {
		return DefaultMinSize, nil
	}
	v, err := s.settings.Get(ctx, SettingMinSize, "")
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < MinMinSize || n > MaxMinSize {
		return DefaultMinSize, nil
	}
	return n, nil
}

// SetMinSize changes the minimum size. Covers are judged against it on the
// next run.
func (s *Service) SetMinSize(ctx context.Context, n int) error {
	if n < MinMinSize || n > MaxMinSize {
		return ErrBadMinSize
	}
	if s.settings == nil {
		return errors.New("covercheck: no settings store")
	}
	return s.settings.Set(ctx, SettingMinSize, strconv.Itoa(n))
}

// Flag is the check result of one album.
type Flag struct {
	AlbumID    int64  `json:"albumId"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	ArtistID   int64  `json:"artistId"`
	Rev        int    `json:"rev"`
	HasRelease bool   `json:"hasRelease"`
	Retouched  bool   `json:"retouched"`
	Status     string `json:"status"`
	// Severity is the worst issue, null without issues.
	Severity *string `json:"severity"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	Format   string  `json:"format"`
	// Source is "local", "embedded", "online", "upload" or "retouch".
	Source string `json:"source"`
	// File is the base name of the file in the music folder the cover comes
	// from (source "local" or "embedded"), so leftovers can be recognised.
	File      string    `json:"file,omitempty"`
	Issues    []Issue   `json:"issues"`
	Error     string    `json:"error,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
}

const flagSelect = `
	SELECT al.id, al.title, ar.name, ar.id, al.art_rev, al.release_group_mbid IS NOT NULL, al.art_source IS NOT DISTINCT FROM 'retouch',
	       cc.status, cc.severity, coalesce(cc.width, 0), coalesce(cc.height, 0), coalesce(cc.format, ''), coalesce(cc.source, ''),
	       cc.issues, coalesce(cc.error, ''), cc.checked_at, coalesce(al.cover_path, '')
	  FROM cover_check cc JOIN albums al ON al.id = cc.album_id JOIN artists ar ON ar.id = al.artist_id`

// currentCond selects the results that belong to the album's current cover
// revision of albums that still have a cover. (The job also compares the file.)
const currentCond = `(al.cover_path IS NOT NULL OR al.art_path IS NOT NULL)
	   AND starts_with(cc.fingerprint, 'r' || al.art_rev || '|')`

func scanFlag(row pgx.Row) (Flag, error) {
	var f Flag
	var local string
	err := row.Scan(&f.AlbumID, &f.Title, &f.Artist, &f.ArtistID, &f.Rev, &f.HasRelease, &f.Retouched,
		&f.Status, &f.Severity, &f.Width, &f.Height, &f.Format, &f.Source, &f.Issues, &f.Error, &f.CheckedAt, &local)
	f.File = fileName(f.Source, local)
	if f.Issues == nil {
		f.Issues = []Issue{}
	}
	return f, err
}

// fileName is the base name of the album's cover_path, if it is the kind of
// file the result was made from.
func fileName(source, coverPath string) string {
	if coverPath == "" || (source != "local" && source != "embedded") ||
		coverfile.IsImage(coverPath) != (source == "local") {
		return ""
	}
	return filepath.Base(coverPath)
}

// Flag returns the current result for an album, ErrNotChecked if there is none.
func (s *Service) Flag(ctx context.Context, id int64) (Flag, error) {
	f, err := scanFlag(s.pool.QueryRow(ctx, flagSelect+` WHERE al.id = $1 AND `+currentCond, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return f, ErrNotChecked
	}
	return f, err
}

// ListFilter selects results for the review queue.
type ListFilter struct {
	// Status is flagged (the default), ignored or failed.
	Status string
	// Severity limits to "problem" or "hint"; Issue to one issue code.
	Severity, Issue string
	Limit, Offset   int
}

// List returns results, problems first, then hints, then by artist and title,
// plus the total number.
func (s *Service) List(ctx context.Context, f ListFilter) ([]Flag, int, error) {
	if f.Status == "" {
		f.Status = StatusFlagged
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	offset := max(f.Offset, 0)
	where := ` WHERE ` + currentCond + ` AND cc.status = $1 AND ($2 = '' OR cc.severity = $2)
	   AND ($3 = '' OR cc.issues @> jsonb_build_array(jsonb_build_object('code', $3::text)))`
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM cover_check cc JOIN albums al ON al.id = cc.album_id`+where,
		f.Status, f.Severity, f.Issue).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, flagSelect+where+`
		 ORDER BY CASE cc.severity WHEN 'problem' THEN 0 WHEN 'hint' THEN 1 ELSE 2 END, ar.name, al.title, al.id
		 LIMIT $4 OFFSET $5`, f.Status, f.Severity, f.Issue, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Flag{}
	for rows.Next() {
		fl, err := scanFlag(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, fl)
	}
	return out, total, rows.Err()
}

// Ignore dismisses the flagged (or failed) result of an album. It stays
// ignored until the cover changes.
func (s *Service) Ignore(ctx context.Context, id int64) (Flag, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE cover_check cc SET status = 'ignored', updated_at = now()
		  FROM albums al
		 WHERE cc.album_id = $1 AND al.id = cc.album_id AND `+currentCond+` AND cc.status IN ('flagged', 'failed')`, id)
	if err != nil {
		return Flag{}, err
	}
	f, ferr := s.Flag(ctx, id)
	if ferr != nil {
		return f, ferr
	}
	if tag.RowsAffected() == 0 && f.Status != StatusIgnored {
		return f, ErrNothingToIgnore
	}
	return f, nil
}

// Unignore puts an ignored result back to what the check found.
func (s *Service) Unignore(ctx context.Context, id int64) (Flag, error) {
	_, err := s.pool.Exec(ctx, `
		UPDATE cover_check cc SET updated_at = now(),
		       status = CASE WHEN cc.error IS NOT NULL THEN 'failed'
		                     WHEN jsonb_array_length(cc.issues) > 0 THEN 'flagged' ELSE 'ok' END
		  FROM albums al
		 WHERE cc.album_id = $1 AND al.id = cc.album_id AND `+currentCond+` AND cc.status = 'ignored'`, id)
	if err != nil {
		return Flag{}, err
	}
	return s.Flag(ctx, id)
}

// album is what a check needs to know about an album.
type album struct {
	id            int64
	title, artist string
	rev           int
	local         string
	artPath       string
	artSource     string
	clean         *bool
}

const albumSelect = `
	SELECT al.id, al.title, ar.name, al.art_rev, coalesce(al.cover_path, ''), coalesce(al.art_path, ''), coalesce(al.art_source, ''), al.art_clean
	  FROM albums al JOIN artists ar ON ar.id = al.artist_id`

func scanAlbum(row pgx.Row) (album, error) {
	var a album
	err := row.Scan(&a.id, &a.title, &a.artist, &a.rev, &a.local, &a.artPath, &a.artSource, &a.clean)
	return a, err
}

// Check looks at the album's cover now and stores the result, whether or not
// the stored one is current.
func (s *Service) Check(ctx context.Context, id int64) (Flag, error) {
	a, err := scanAlbum(s.pool.QueryRow(ctx, albumSelect+` WHERE al.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Flag{}, ErrNoAlbum
	}
	if err != nil {
		return Flag{}, err
	}
	if a.local == "" && a.artPath == "" {
		return Flag{}, ErrNoCover
	}
	minSize, err := s.MinSize(ctx)
	if err != nil {
		return Flag{}, err
	}
	if _, err := s.process(ctx, a, minSize); err != nil {
		return Flag{}, err
	}
	return s.Flag(ctx, id)
}

// fingerprint says which image a result is about. It starts with the art
// revision, so results of an older cover are recognised in SQL.
func fingerprint(rev int, f coverfile.File, err error) string {
	switch {
	case errors.Is(err, coverfile.ErrNoCover):
		return fmt.Sprintf("r%d|missing", rev)
	case err != nil:
		return fmt.Sprintf("r%d|unreadable", rev)
	}
	return fmt.Sprintf("r%d|%s|%s|%d|%d", rev, f.Kind, f.Path, f.Size, f.ModTime.UnixMicro())
}

// sourceOf names where the checked image came from.
func sourceOf(a album, f coverfile.File) string {
	switch f.Kind {
	case coverfile.KindStored:
		if a.artSource == retouch.SourceRetouch {
			return "retouch"
		}
		if a.artSource == "upload" { // artwork.SourceUpload
			return "upload"
		}
		return "online"
	case coverfile.KindEmbedded:
		return "embedded"
	}
	return "local"
}

// outcome is a result before it is stored.
type outcome struct {
	status, severity string
	width, height    int
	format, source   string
	issues           []Issue
	errMsg           string
}

// process checks one album, stores the result and returns its status.
func (s *Service) process(ctx context.Context, a album, minSize int) (string, error) {
	f, err := s.covers.Find(a.artPath, a.local)
	fp := fingerprint(a.rev, f, err)
	o := s.examine(ctx, a, f, err, minSize)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return o.status, s.store(ctx, a.id, fp, o)
}

// examine reads and analyses the cover found as f (or not found, ferr).
func (s *Service) examine(ctx context.Context, a album, f coverfile.File, ferr error, minSize int) outcome {
	if ferr != nil {
		return failure(ferr, "")
	}
	src := sourceOf(a, f)
	data, err := s.covers.Read(f)
	if err != nil {
		return failure(err, src)
	}
	res, err := Analyze(data, minSize)
	if err != nil {
		o := failure(err, src)
		o.width, o.height, o.format = res.Width, res.Height, res.Format
		return o
	}
	o := outcome{width: res.Width, height: res.Height, format: res.Format, source: src, issues: res.Issues}
	o.issues = append(o.issues, s.serviceIssues(ctx, a)...)
	SortIssues(o.issues)
	o.severity = Worst(o.issues)
	o.status = StatusOK
	if len(o.issues) > 0 {
		o.status = StatusFlagged
	}
	return o
}

func failure(err error, source string) outcome {
	msg := err.Error()
	switch {
	case errors.Is(err, coverfile.ErrNoCover):
		msg = "the cover file is missing"
	case errors.Is(err, ErrTooLarge), errors.Is(err, coverfile.ErrTooLarge):
		// keep the message
	case errors.Is(err, os.ErrPermission):
		msg = "the cover file cannot be read"
	}
	return outcome{status: StatusFailed, source: source, errMsg: msg}
}

// serviceIssues are the issues that don't come from the image: the Parental
// Advisory logo found by the retouch feature.
func (s *Service) serviceIssues(ctx context.Context, a album) []Issue {
	var out []Issue
	if score, ok := s.advisory(ctx, a); ok {
		out = append(out, Issue{Code: CodeParentalAdvisory, Severity: SeverityProblem, Value: round(score, 2)})
	}
	return out
}

// advisory returns the score of a Parental Advisory logo the retouch feature
// found on the current cover. If it never looked at this cover, or its result is
// outdated (see retouch.OutdatedSQL), and its service is up, it asks for
// detection (no rendering). Errors of the service are not errors of the check;
// an outdated finding is reported until a detection succeeds.
func (s *Service) advisory(ctx context.Context, a album) (float64, bool) {
	read := func() (score float64, found, seen bool) {
		var status string
		var sc *float32
		var outdated bool
		err := s.pool.QueryRow(ctx, `SELECT cr.status, cr.score, `+retouch.OutdatedSQL+`
			  FROM cover_retouch cr WHERE cr.album_id = $2 AND cr.base_rev = $3`,
			s.retouch.DetectorVersion(ctx), a.id, a.rev).Scan(&status, &sc, &outdated)
		if err != nil {
			return 0, false, false
		}
		if sc != nil {
			score = float64(*sc)
		}
		return score, status == retouch.StatusFound || status == retouch.StatusReady, !outdated
	}
	score, found, seen := read()
	if seen {
		return score, found
	}
	// Albums marked clean are skipped, like the retouch job does.
	if (a.clean != nil && *a.clean) || a.artSource == retouch.SourceRetouch || !s.retouch.Enabled() ||
		s.paFails.Load() >= maxPAFailures || !s.retouch.Available(ctx) {
		return score, found
	}
	if _, err := s.retouch.Detect(ctx, a.id); err != nil {
		if ctx.Err() == nil && !errors.Is(err, retouch.ErrChanged) {
			s.paFails.Add(1)
			s.log.Debug("cover check: logo detection failed", "album", a.id, "err", err)
		}
		return score, found
	}
	s.paFails.Store(0)
	score, found, _ = read()
	return score, found
}

// store saves a result. An ignored result stays ignored while the image is the
// same and the album still has issues.
func (s *Service) store(ctx context.Context, id int64, fp string, o outcome) error {
	issues := o.issues
	if issues == nil {
		issues = []Issue{}
	}
	js, err := json.Marshal(issues)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO cover_check (album_id, fingerprint, version, status, severity, width, height, format, source, issues, error, checked_at, updated_at)
		VALUES ($1, $2, $3, $4, nullif($5, ''), nullif($6, 0), nullif($7, 0), nullif($8, ''), nullif($9, ''), $10::jsonb, nullif($11, ''), now(), now())
		ON CONFLICT (album_id) DO UPDATE SET
		       status = CASE WHEN cover_check.status = 'ignored' AND cover_check.fingerprint = EXCLUDED.fingerprint
		                          AND EXCLUDED.status = 'flagged' THEN 'ignored' ELSE EXCLUDED.status END,
		       fingerprint = EXCLUDED.fingerprint, version = EXCLUDED.version, severity = EXCLUDED.severity,
		       width = EXCLUDED.width, height = EXCLUDED.height, format = EXCLUDED.format, source = EXCLUDED.source,
		       issues = EXCLUDED.issues, error = EXCLUDED.error, checked_at = EXCLUDED.checked_at, updated_at = EXCLUDED.updated_at`,
		id, fp, checkerVersion, o.status, o.severity, o.width, o.height, o.format, o.source, string(js), o.errMsg)
	return err
}
