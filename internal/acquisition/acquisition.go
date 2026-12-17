// Package acquisition is the request side of getting music that isn't in the
// library yet: people ask for albums and artists ("wishes"), admins approve,
// approved albums become wanted albums and approved artists are monitored.
//
// Everything is keyed by MusicBrainz IDs. MusicBrainz data about things that
// may not be in the library (search results, artist discographies) is cached
// in the catalog tables so page views don't cost MusicBrainz requests.
//
// Nothing is searched or downloaded here yet; wanted albums wait for the
// search and download pipeline that builds on this package.
package acquisition

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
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
	// ErrNotFound means the ID is unknown (here or at MusicBrainz).
	ErrNotFound = errors.New("not found")
	// ErrBadID means a MusicBrainz ID is malformed.
	ErrBadID = errors.New("invalid musicbrainz id")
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
	covers   *coverFetcher
	log      *slog.Logger
	now      func() time.Time

	// refresh serializes discography refreshes: MusicBrainz is rate limited
	// anyway, and a second visitor then finds the cache filled.
	refresh sync.Mutex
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
	// CoverArtURL is the Cover Art Archive; empty means the public one.
	CoverArtURL string
	Version     string
	Log         *slog.Logger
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
		pool: o.Pool, settings: o.Settings, mb: o.MB, online: o.Online, log: o.Log, now: o.Now,
		covers: newCoverFetcher(o.CoverArtURL, o.Version),
	}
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

// Info is what the web app needs to know before offering request buttons.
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
}

// Info returns the rules and how much of the quota a person has used.
func (s *Service) Info(ctx context.Context, who Actor) (Info, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return Info{}, err
	}
	in := Info{Online: s.online, Approval: st.Approval, WeeklyQuota: st.WeeklyQuota, Remaining: -1}
	used, resets, err := s.quotaUsed(ctx, who.ID)
	if err != nil {
		return Info{}, err
	}
	in.Used = used
	if !who.Admin && st.WeeklyQuota > 0 {
		in.Remaining = max(st.WeeklyQuota-used, 0)
		if used > 0 {
			in.ResetsAt = &resets
		}
	}
	if who.Admin {
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM requests WHERE status = 'pending'`).Scan(&in.Pending); err != nil {
			return Info{}, err
		}
	}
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
