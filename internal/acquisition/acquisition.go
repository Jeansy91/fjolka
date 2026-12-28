// Package acquisition is the request side of getting music that isn't in the
// library yet: people ask for albums and artists ("wishes"), admins approve,
// approved albums become wanted albums and approved artists are monitored.
//
// Everything is keyed by MusicBrainz IDs. MusicBrainz data about things that
// may not be in the library (search results, artist discographies) is cached
// in the catalog tables so page views don't cost MusicBrainz requests.
//
// Wanted albums are searched through Prowlarr, the best release goes to a
// download client (qBittorrent or SABnzbd) and a background job follows the
// download (see Run). Matching and scoring of releases is in package release.
package acquisition

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/deezer"
	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/prowlarr"
	"github.com/jeansy91/fjolka/internal/settings"
)

// Setting keys and values, see Settings.
const (
	SettingApproval    = "requests.approval"
	SettingWeeklyQuota = "requests.weekly_quota"

	// ApprovalAlways: requests of members wait for an admin (the default).
	ApprovalAlways = "always"
	// ApprovalNever: requests of members are approved right away.
	ApprovalNever = "never"

	// MaxWeeklyQuota is the highest quota an admin can set.
	MaxWeeklyQuota = 1000
)

// DiscographyTTL is how long a cached discography is used before MusicBrainz
// is asked again.
const DiscographyTTL = 7 * 24 * time.Hour

// QuotaWindow is the period the weekly quota counts over.
const QuotaWindow = 7 * 24 * time.Hour

var (
	// ErrOffline means online lookups are switched off (FJOLKA_METADATA_ONLINE).
	ErrOffline = errors.New("online lookups are switched off")
	// ErrUnavailable means MusicBrainz didn't answer and nothing is cached.
	ErrUnavailable = errors.New("musicbrainz is not reachable")
	// ErrDeezerUnavailable means Deezer didn't answer a search.
	ErrDeezerUnavailable = errors.New("deezer is not reachable")
	// ErrDeezerOff means the Deezer search is switched off (FJOLKA_DEEZER_SEARCH).
	ErrDeezerOff = errors.New("the deezer search is switched off")
	// ErrNotFound means the ID is unknown (here or at MusicBrainz).
	ErrNotFound = errors.New("not found")
	// ErrBadID means a MusicBrainz ID is malformed.
	ErrBadID = errors.New("invalid musicbrainz id")
	// ErrBadFilter means a list was asked for with a filter it doesn't have.
	ErrBadFilter = errors.New("invalid filter")
	// ErrBadKind means a request is neither for an album nor for an artist.
	ErrBadKind = errors.New("kind must be album or artist")
	// ErrNoMBID means a library artist has no MusicBrainz ID yet.
	ErrNoMBID = errors.New("artist has no musicbrainz id")

	// The duplicate errors tell why a request is refused.
	ErrInLibrary = errors.New("already in the library")
	ErrWanted    = errors.New("already wanted")
	ErrRequested = errors.New("already requested")
	ErrMonitored = errors.New("artist is already monitored")

	// ErrQuota is returned (as *QuotaError) when the weekly quota is used up.
	ErrQuota = errors.New("weekly request quota used up")
	// ErrNotPending means the request was already decided or cancelled.
	ErrNotPending = errors.New("request is not pending")
)

// QuotaError says how many requests a person made and when the next one is
// possible. It matches ErrQuota with errors.Is.
type QuotaError struct {
	Limit, Used int
	// ResetsAt is when the oldest counted request leaves the window.
	ResetsAt time.Time
}

func (e *QuotaError) Error() string   { return ErrQuota.Error() }
func (e *QuotaError) Is(t error) bool { return t == ErrQuota }

// Actor is the person doing something.
type Actor struct {
	ID    int64
	Admin bool
}

// Service holds the acquisition logic. It is safe for concurrent use.
type Service struct {
	pool     *pgxpool.Pool
	settings *settings.Store
	mb       *musicbrainz.Client
	online   bool
	// deezer is the second search source; nil when switched off.
	deezer *deezer.Client
	// found keeps search answers of MusicBrainz and Deezer for a while.
	found  searchCache
	covers *coverFetcher
	log    *slog.Logger
	now    func() time.Time

	// refresh serializes discography refreshes: MusicBrainz is rate limited
	// anyway, and a second visitor then finds the cache filled.
	refresh sync.Mutex

	keys           Sealer
	version        string
	libraryDir     string
	downloadsDirs  []string
	scan           func(ctx context.Context, dir string, reread bool) error
	coverPick      CoverPicker
	images         importer.Encoder
	lyr            LyricsFetcher
	lyrInterval    time.Duration
	tagPolicy      *importer.TagPolicy
	searchInterval time.Duration
	clientTimeout  time.Duration
	// folderSettle is how long a download in the completed folder must stay
	// unchanged before it counts as finished; zero = defaultFolderSettle.
	folderSettle time.Duration
	wake         chan struct{}
	searchWake   chan struct{}
	releaseWake  chan struct{}
	radarWake    chan struct{}
	releasePause time.Duration

	// mu guards the fields below.
	mu          sync.Mutex
	prowlarr    *prowlarr.Client
	prowlarrURL string
	prowlarrKey string
	// folderSeen is what the last check saw of downloads that are looked up in the completed folder.
	folderSeen      map[int64]folderState
	searches        map[string]cachedSearch
	clientDown      map[int64]bool
	releaseFail     map[string]time.Time
	lastUpgradeScan time.Time
	radarQueue      map[int64]bool
	onImported      func()
	onAlbum         func(ctx context.Context, albumDir string)
	coveredBy       CoveredByFunc

	leftovers leftoverState
}

// Options configure a Service.
type Options struct {
	Pool     *pgxpool.Pool
	Settings *settings.Store
	// MB is the shared MusicBrainz client (and with it the rate limit).
	MB *musicbrainz.Client
	// Online false switches all MusicBrainz and Cover Art Archive lookups off;
	// cached data is still served.
	Online bool
	// Deezer searches Deezer too; nil switches that source off.
	Deezer *deezer.Client
	// CoverArtURL is the Cover Art Archive; empty means the public one.
	CoverArtURL string
	Version     string
	Log         *slog.Logger
	// Keys encrypt the secrets of download clients and Prowlarr. Without
	// them secrets can't be stored.
	Keys Sealer
	// MusicDir is the library folder finished downloads are imported into. Empty
	// switches the importer off; a read-only library is fine until something is imported.
	MusicDir string
	// DownloadsDirs are the folders finished downloads are read from, as Fjolka
	// sees them. Path mappings and imports stay inside them. None switches the importer off.
	DownloadsDirs []string
	// Scan reads one folder of the library into the database after an import;
	// reread also reads files that haven't changed (a cover file appeared).
	Scan func(ctx context.Context, dir string, reread bool) error
	// Covers picks the cover of an album the way the artwork system would.
	// Without it only the cover of the download is used.
	Covers CoverPicker
	// Images converts covers to JPEG for the folder and the files; nil leaves
	// JPEG and small PNG covers as they are and skips the others.
	Images importer.Encoder
	// Lyrics saves lyrics next to imported files; nil switches that off.
	Lyrics LyricsFetcher
	// LyricsInterval is the pause between two lyrics lookups (default 1
	// second; negative disables it, for tests).
	LyricsInterval time.Duration
	// TagPolicy fixes which tags imported files keep besides MusicBrainz's
	// own (for tests); nil means the admin's settings (Import settings).
	TagPolicy *importer.TagPolicy
	// SearchInterval is the minimum time between two Prowlarr searches
	// (default 1 second; negative disables the limit, for tests).
	SearchInterval time.Duration
	// ClientTimeout is the timeout of requests to download clients (default 30 seconds).
	ClientTimeout time.Duration
	// ReleasePause is the pause between two artists of the release check (default 10 seconds; negative disables it, for tests).
	ReleasePause time.Duration
	// Now is for tests.
	Now func() time.Time
}

func New(o Options) *Service {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Service{
		pool: o.Pool, settings: o.Settings, mb: o.MB, online: o.Online, deezer: o.Deezer, log: o.Log, now: o.Now,
		covers: newCoverFetcher(o.CoverArtURL, o.Version),
		keys:   o.Keys, version: o.Version, libraryDir: cleanDir(o.MusicDir), downloadsDirs: cleanDirs(o.DownloadsDirs), scan: o.Scan, coverPick: o.Covers, images: o.Images, lyr: o.Lyrics, lyrInterval: lyricsInterval(o.LyricsInterval), tagPolicy: o.TagPolicy, searchInterval: o.SearchInterval, clientTimeout: o.ClientTimeout,
		wake: make(chan struct{}, 1), searchWake: make(chan struct{}, 1), releaseWake: make(chan struct{}, 1), radarWake: make(chan struct{}, 1), releasePause: releasePauseFor(o.ReleasePause),
	}
}

func releasePauseFor(d time.Duration) time.Duration {
	switch {
	case d == 0:
		return releasePause
	case d < 0:
		return 0
	}
	return d
}

func lyricsInterval(d time.Duration) time.Duration {
	switch {
	case d == 0:
		return time.Second
	case d < 0:
		return 0
	}
	return d
}

// policyFor is the tag policy of imports: the one fixed in the options, else
// the admin's settings.
func (s *Service) policyFor(cfg ImportSettings) importer.TagPolicy {
	if s.tagPolicy != nil {
		return *s.tagPolicy
	}
	return cfg.TagPolicy()
}

func cleanDirs(ps []string) []string {
	var out []string
	for _, p := range ps {
		if d := cleanDir(strings.TrimSpace(p)); d != "" {
			out = append(out, d)
		}
	}
	return out
}

func cleanDir(p string) string {
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return filepath.Clean(p)
}

// Online reports whether MusicBrainz lookups are switched on.
func (s *Service) Online() bool { return s.online }

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// NormalizeID lowercases a MusicBrainz ID and checks its format.
func NormalizeID(id string) (string, error) {
	if !uuidRe.MatchString(id) {
		return "", ErrBadID
	}
	return strings.ToLower(id), nil
}

// Settings are the rules for requests, set by admins.
type Settings struct {
	// Approval is ApprovalAlways or ApprovalNever.
	Approval string `json:"approval"`
	// WeeklyQuota is the number of requests a member may make in seven days;
	// 0 means unlimited. Admins have no quota.
	WeeklyQuota int `json:"weeklyQuota"`
}

// Settings reads the rules.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	a, err := s.settings.Get(ctx, SettingApproval, ApprovalAlways)
	if err != nil {
		return Settings{}, err
	}
	if a != ApprovalNever {
		a = ApprovalAlways
	}
	q, err := s.settings.Get(ctx, SettingWeeklyQuota, "0")
	if err != nil {
		return Settings{}, err
	}
	n, err := strconv.Atoi(q)
	if err != nil || n < 0 {
		n = 0
	}
	return Settings{Approval: a, WeeklyQuota: min(n, MaxWeeklyQuota)}, nil
}

// ErrBadSettings means a setting value is out of range.
var ErrBadSettings = errors.New("invalid request settings")

// SetSettings changes the rules; nil fields stay as they are.
func (s *Service) SetSettings(ctx context.Context, approval *string, quota *int) error {
	if approval != nil && *approval != ApprovalAlways && *approval != ApprovalNever {
		return ErrBadSettings
	}
	if quota != nil && (*quota < 0 || *quota > MaxWeeklyQuota) {
		return ErrBadSettings
	}
	if approval != nil {
		if err := s.settings.Set(ctx, SettingApproval, *approval); err != nil {
			return err
		}
	}
	if quota != nil {
		if err := s.settings.Set(ctx, SettingWeeklyQuota, strconv.Itoa(*quota)); err != nil {
			return err
		}
	}
	return nil
}

// Rules are the rules that apply to one person: their own override where
// set, else the server default.
type Rules struct {
	// Approval is ApprovalAlways or ApprovalNever; admins always get never.
	Approval string
	// WeeklyQuota is the requests per seven days, 0 = unlimited; admins 0.
	WeeklyQuota int
}

// queryRower is satisfied by the pool and by transactions.
type queryRower interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// Override is a person's own request rules; nil fields use the default.
type Override struct {
	// Approval is nil, ApprovalAlways or ApprovalNever.
	Approval *string `json:"approval"`
	// WeeklyQuota is nil (default), 0 (unlimited) or N per seven days.
	WeeklyQuota *int `json:"weeklyQuota"`
}

func (o Override) valid() bool {
	if o.Approval != nil && *o.Approval != ApprovalAlways && *o.Approval != ApprovalNever {
		return false
	}
	return o.WeeklyQuota == nil || (*o.WeeklyQuota >= 0 && *o.WeeklyQuota <= MaxWeeklyQuota)
}

// resolve applies the override to the defaults. Admins ignore both.
func resolve(def Settings, o Override, admin bool) Rules {
	if admin {
		return Rules{Approval: ApprovalNever}
	}
	r := Rules(def)
	if o.Approval != nil {
		r.Approval = *o.Approval
	}
	if o.WeeklyQuota != nil {
		r.WeeklyQuota = *o.WeeklyQuota
	}
	return r
}

func (s *Service) override(ctx context.Context, q queryRower, userID int64) (Override, error) {
	var o Override
	err := q.QueryRow(ctx, `SELECT request_approval, request_weekly_quota FROM users WHERE id = $1`, userID).
		Scan(&o.Approval, &o.WeeklyQuota)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, ErrNotFound
	}
	return o, err
}

// rulesFor returns the effective rules of a person.
func (s *Service) rulesFor(ctx context.Context, q queryRower, who Actor) (Rules, error) {
	def, err := s.Settings(ctx)
	if err != nil {
		return Rules{}, err
	}
	if who.Admin {
		return resolve(def, Override{}, true), nil
	}
	o, err := s.override(ctx, q, who.ID)
	if err != nil {
		return Rules{}, err
	}
	return resolve(def, o, false), nil
}

// UserOverride is a person's override as listed for admins.
type UserOverride struct {
	ID int64 `json:"id"`
	Override
}

// UserOverrides lists the overrides of everybody who has one or more.
func (s *Service) UserOverrides(ctx context.Context) ([]UserOverride, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, request_approval, request_weekly_quota FROM users
		 WHERE request_approval IS NOT NULL OR request_weekly_quota IS NOT NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UserOverride{}
	for rows.Next() {
		var u UserOverride
		if err := rows.Scan(&u.ID, &u.Approval, &u.WeeklyQuota); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// SetUserOverride replaces a person's override; nil fields go back to the
// default. ErrNotFound for unknown people, ErrBadSettings for bad values.
func (s *Service) SetUserOverride(ctx context.Context, userID int64, o Override) error {
	if !o.valid() {
		return ErrBadSettings
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE users SET request_approval = $2, request_weekly_quota = $3 WHERE id = $1`,
		userID, o.Approval, o.WeeklyQuota)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Info is what the web app needs to know before offering request buttons.
// Approval and WeeklyQuota are the person's effective rules.
type Info struct {
	// Online is false when MusicBrainz lookups are switched off.
	Online      bool   `json:"online"`
	Approval    string `json:"approval"`
	WeeklyQuota int    `json:"weeklyQuota"`
	// Used is how many requests the person made in the last seven days;
	// Remaining is what is left (-1 = unlimited, always for admins).
	Used      int        `json:"used"`
	Remaining int        `json:"remaining"`
	ResetsAt  *time.Time `json:"resetsAt"`
	// Pending is the number of requests waiting for approval; admins only.
	Pending int `json:"pending"`
	// DownloadsConfigured is true when Prowlarr and a download client are
	// set up, so wanted albums are searched and downloaded.
	DownloadsConfigured bool `json:"downloadsConfigured"`
	// AutoFetch is true when new music can be loaded for the person's mixes
	// automatically: no request limits and downloads set up. Whether it
	// happens depends on their own switch (users.discovery_fetch).
	AutoFetch bool `json:"autoFetch"`
}

// Info returns the person's effective rules and how much of the quota they
// have used.
func (s *Service) Info(ctx context.Context, who Actor) (Info, error) {
	rules, err := s.rulesFor(ctx, s.pool, who)
	if err != nil {
		return Info{}, err
	}
	in := Info{Online: s.online, Approval: rules.Approval, WeeklyQuota: rules.WeeklyQuota, Remaining: -1}
	used, resets, err := s.quotaUsed(ctx, who.ID)
	if err != nil {
		return Info{}, err
	}
	in.Used = used
	if rules.WeeklyQuota > 0 {
		in.Remaining = max(rules.WeeklyQuota-used, 0)
		if used > 0 {
			in.ResetsAt = &resets
		}
	}
	if who.Admin {
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM requests WHERE status = 'pending'`).Scan(&in.Pending); err != nil {
			return Info{}, err
		}
	}
	if in.DownloadsConfigured, err = s.Configured(ctx); err != nil {
		return Info{}, err
	}
	in.AutoFetch = in.DownloadsConfigured && rules.Approval == ApprovalNever && rules.WeeklyQuota == 0
	return in, nil
}

// quotaUsed counts a person's requests of the last seven days (cancelled
// ones don't count) and returns when the oldest of them leaves the window.
func (s *Service) quotaUsed(ctx context.Context, userID int64) (int, time.Time, error) {
	since := s.now().Add(-QuotaWindow)
	var n int
	var oldest *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT count(*), min(created_at) FROM requests
		 WHERE user_id = $1 AND status <> 'cancelled' AND created_at > $2`, userID, since).Scan(&n, &oldest)
	if err != nil {
		return 0, time.Time{}, err
	}
	var resets time.Time
	if oldest != nil {
		resets = oldest.Add(QuotaWindow)
	}
	return n, resets, nil
}
