package playlistimport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/playlists"
)

// Row states (see migration 0024).
const (
	StatusPending  = "pending"
	StatusMatched  = "matched"
	StatusMissing  = "missing"
	StatusQueued   = "queued"
	StatusNotFound = "not_found"
	StatusRemoved  = "removed"
)

// MaxQueuedAlbums is how many albums of one import may be wanted (and not yet
// imported) at the same time when they are loaded automatically. The rest
// follows as these arrive, so a list of 400 songs doesn't flood the indexers.
const MaxQueuedAlbums = 50

// Acquirer is what the import needs of the acquisition service.
type Acquirer interface {
	// CanFetch reports whether albums can be loaded for the person without asking.
	CanFetch(ctx context.Context, userID int64) (bool, error)
	// QueueAlbums makes the albums wanted for the person and returns the MBIDs
	// that are wanted and not yet imported (also those somebody else wanted).
	QueueAlbums(ctx context.Context, userID int64, albums []acquisition.Album) ([]string, error)
}

// Service imports playlists. It is safe for concurrent use.
type Service struct {
	pool   *pgxpool.Pool
	pl     *playlists.Store
	mb     *musicbrainz.Client
	acq    Acquirer
	reg    *Registry
	online bool
	log    *slog.Logger
	now    func() time.Time

	wake chan struct{}
	// deep is set when the library changed (an album arrived): the next round
	// looks at the unresolved songs by name again.
	deep         atomic.Bool
	lastDeep     time.Time
	deepEvery    time.Duration
	lookupBatch  int
	syncInterval time.Duration
}

// Options configure a Service.
type Options struct {
	Pool      *pgxpool.Pool
	Playlists *playlists.Store
	// MB is the shared MusicBrainz client (and with it the rate limit).
	MB *musicbrainz.Client
	// Acquisition may be nil: nothing is loaded then.
	Acquisition Acquirer
	// Registry defaults to DefaultRegistry with the real addresses.
	Registry *Registry
	// Online false switches MusicBrainz lookups off; songs that are not in the
	// library are then "not found".
	Online bool
	Log    *slog.Logger
	Now    func() time.Time
	// DeepEvery is the least time between two looks at all unresolved songs by
	// name (default 5 minutes; negative disables the pause, for tests).
	DeepEvery time.Duration
}

func New(o Options) *Service {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Registry == nil {
		o.Registry = DefaultRegistry(ProviderOptions{})
	}
	switch {
	case o.DeepEvery == 0:
		o.DeepEvery = 5 * time.Minute
	case o.DeepEvery < 0:
		o.DeepEvery = 0
	}
	return &Service{
		pool: o.Pool, pl: o.Playlists, mb: o.MB, acq: o.Acquisition, reg: o.Registry, online: o.Online, log: o.Log, now: o.Now,
		wake: make(chan struct{}, 1), deepEvery: o.DeepEvery, lookupBatch: 20, syncInterval: 24 * time.Hour,
	}
}

// Registry returns the providers.
func (s *Service) Registry() *Registry { return s.reg }

// Online reports whether MusicBrainz lookups are on.
func (s *Service) Online() bool { return s.online }

// Kick wakes the background job.
func (s *Service) Kick() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// LibraryChanged wakes the job and asks it to look at the unresolved songs
// again (an album was imported).
func (s *Service) LibraryChanged() {
	s.deep.Store(true)
	s.Kick()
}

// Counts are the rows of an import by state.
type Counts struct {
	Pending  int `json:"pending"`
	Matched  int `json:"matched"`
	Missing  int `json:"missing"`
	Queued   int `json:"queued"`
	NotFound int `json:"notFound"`
	Removed  int `json:"removed"`
}

// Import is an imported playlist as the web app shows it.
type Import struct {
	ID           int64      `json:"id"`
	PlaylistID   int64      `json:"playlistId"`
	Provider     string     `json:"provider"`
	ProviderName string     `json:"providerName"`
	SourceURL    string     `json:"sourceUrl"`
	SourceName   string     `json:"sourceName"`
	ImageURL     string     `json:"imageUrl"`
	Sync         bool       `json:"sync"`
	FetchMissing bool       `json:"fetchMissing"`
	Truncated    bool       `json:"truncated"`
	CreatedAt    time.Time  `json:"createdAt"`
	LastSyncedAt *time.Time `json:"lastSyncedAt"`
	LastError    string     `json:"lastError"`
	Total        int        `json:"total"`
	Counts       Counts     `json:"counts"`
	// Working is true while songs are looked up or the source is read again.
	Working bool `json:"working"`
	// CanFetch: missing albums are loaded automatically for this person (no
	// request limits, downloads set up) and the import's fetchMissing is on.
	CanFetch bool `json:"canFetch"`
	// QueuedAlbums are the albums that are wanted (and not yet imported) for the
	// missing songs; MissingAlbums the albums nobody asked for yet. With
	// CanFetch, those follow automatically, MaxQueuedAlbums at a time.
	QueuedAlbums  int `json:"queuedAlbums"`
	MissingAlbums int `json:"missingAlbums"`
}

// Preview is what a link leads to, without importing it.
type Preview struct {
	Provider     string `json:"provider"`
	ProviderName string `json:"providerName"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	ImageURL     string `json:"imageUrl"`
	URL          string `json:"url"`
	TrackCount   int    `json:"trackCount"`
	Truncated    bool   `json:"truncated"`
}

// CreateOptions are the choices of a person when they import.
type CreateOptions struct {
	// Name of the Fjolka playlist; empty takes the name of the source.
	Name string
	// Sync reads the source again every day and appends new songs.
	Sync bool
	// FetchMissing loads the albums of missing songs automatically, if the person may.
	FetchMissing bool
}

// Preview reads the playlist behind a link and says what it is.
func (s *Service) Preview(ctx context.Context, userID int64, link string) (Preview, error) {
	p, ref, err := s.reg.Detect(link)
	if err != nil {
		return Preview{}, err
	}
	src, err := fetchWith(ctx, p, userID, ref)
	if err != nil {
		return Preview{}, err
	}
	return Preview{
		Provider: p.ID(), ProviderName: p.Name(), Name: src.Name, Description: trimDesc(src.Description, 300), ImageURL: safeImage(src.ImageURL),
		URL: safeImage(src.URL), TrackCount: len(src.Tracks), Truncated: src.Truncated,
	}, nil
}

// Create imports the playlist behind a link: it reads it, matches the songs with the library
// and makes the playlist; the rest happens in the background.
func (s *Service) Create(ctx context.Context, userID int64, link string, o CreateOptions) (Import, error) {
	p, ref, err := s.reg.Detect(link)
	if err != nil {
		return Import{}, err
	}
	src, err := fetchWith(ctx, p, userID, ref)
	if err != nil {
		return Import{}, err
	}
	return s.create(ctx, userID, p, ref, src, o)
}

// CreateFromRef imports a playlist by provider and reference (what
// ImportedRefs and the lists of connected accounts name), e.g. "spotify" and
// a playlist id or "me:liked".
func (s *Service) CreateFromRef(ctx context.Context, userID int64, provider, ref string, o CreateOptions) (Import, error) {
	p, ok := s.reg.Get(provider)
	if !ok || provider == "file" || ref == "" || len(ref) > 256 {
		return Import{}, ErrUnsupported
	}
	src, err := fetchWith(ctx, p, userID, ref)
	if err != nil {
		return Import{}, err
	}
	return s.create(ctx, userID, p, ref, src, o)
}

// ImportedRefs returns the references of the person's imports of a provider,
// with the playlist each became.
func (s *Service) ImportedRefs(ctx context.Context, userID int64, provider string) (map[string]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT external_ref, playlist_id FROM playlist_imports WHERE user_id = $1 AND provider = $2 AND external_ref <> ''`, userID, provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var ref string
		var id int64
		if err := rows.Scan(&ref, &id); err != nil {
			return nil, err
		}
		out[ref] = id
	}
	return out, rows.Err()
}

// CreateFromFile imports an uploaded CSV export.
func (s *Service) CreateFromFile(ctx context.Context, userID int64, r io.Reader, filename string, o CreateOptions) (Import, error) {
	p, _ := s.reg.Get("file")
	if p == nil {
		return Import{}, ErrUnsupported
	}
	src, err := ParseCSV(r, filename)
	if err != nil {
		return Import{}, err
	}
	o.Sync = false
	return s.create(ctx, userID, p, "", src, o)
}

func (s *Service) create(ctx context.Context, userID int64, p Provider, ref string, src Source, o CreateOptions) (Import, error) {
	if o.Sync && p.ID() == "file" {
		return Import{}, ErrNoSync
	}
	if len(src.Tracks) == 0 {
		return Import{}, ErrEmpty
	}
	if len(src.Tracks) > MaxTracks {
		src.Tracks, src.Truncated = src.Tracks[:MaxTracks], true
	}
	src.ImageURL = safeImage(src.ImageURL)
	src.URL = safeImage(src.URL)
	// Fast and local: what the library has is in the playlist at once.
	ms, err := s.matchLocal(ctx, src.Tracks, createFallbacks)
	if err != nil {
		return Import{}, err
	}
	var songs []int64
	for _, m := range ms {
		if m != 0 {
			songs = append(songs, m)
		}
	}
	name := strings.TrimSpace(o.Name)
	if name == "" {
		name = strings.TrimSpace(src.Name)
	}
	if name == "" {
		name = p.Name()
	}
	if utf8.RuneCountInString(name) > playlists.MaxName {
		name = string([]rune(name)[:playlists.MaxName])
	}
	if err := playlists.ValidName(name); err != nil {
		return Import{}, err
	}
	playlistID, err := s.pl.Create(ctx, userID, name, songs)
	if err != nil {
		return Import{}, err
	}
	if d := trimDesc(src.Description, playlists.MaxComment); d != "" {
		c := d
		_ = s.pl.Update(ctx, userID, playlistID, playlists.Patch{Comment: &c})
	}
	id, err := s.insertImport(ctx, userID, playlistID, p.ID(), ref, src, ms, o)
	if err != nil {
		_ = s.pl.Delete(context.WithoutCancel(ctx), userID, playlistID)
		return Import{}, err
	}
	s.Kick()
	return s.Get(ctx, userID, id)
}

func (s *Service) insertImport(ctx context.Context, userID, playlistID int64, provider, ref string, src Source, ms []int64, o CreateOptions) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	now := s.now()
	var id int64
	err = tx.QueryRow(ctx, `
		INSERT INTO playlist_imports (user_id, playlist_id, provider, external_ref, source_url, source_name, image_url, sync, fetch_missing, truncated, created_at, last_synced_at, last_checked_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11, $11) RETURNING id`,
		userID, playlistID, provider, ref, src.URL, src.Name, src.ImageURL, o.Sync, o.FetchMissing, src.Truncated, now).Scan(&id)
	if err != nil {
		return 0, err
	}
	rows := make([][]any, len(src.Tracks))
	for i, t := range src.Tracks {
		status, song, inserted := StatusPending, (*int64)(nil), false
		switch {
		case ms[i] != 0:
			status, inserted = StatusMatched, true
			song = &ms[i]
		case !s.online:
			status = StatusNotFound
		}
		rows[i] = []any{id, i, t.Title, nonNilStrings(t.Artists), t.Album, t.ISRC, t.DurationMs, t.Explicit, t.ExternalID, status, song, inserted}
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"playlist_import_tracks"},
		[]string{"import_id", "position", "title", "artists", "album", "isrc", "duration_ms", "explicit", "external_id", "status", "song_id", "inserted"},
		pgx.CopyFromRows(rows)); err != nil {
		return 0, err
	}
	return id, tx.Commit(ctx)
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

const selectImport = `
	SELECT i.id, i.playlist_id, i.provider, i.source_url, i.source_name, i.image_url, i.sync, i.sync_requested, i.fetch_missing, i.truncated,
	       i.created_at, i.last_synced_at, i.last_error, i.user_id
	  FROM playlist_imports i`

type importRow struct {
	Import
	syncRequested bool
	userID        int64
}

func scanImport(row pgx.Row) (importRow, error) {
	var r importRow
	err := row.Scan(&r.ID, &r.PlaylistID, &r.Provider, &r.SourceURL, &r.SourceName, &r.ImageURL, &r.Sync, &r.syncRequested, &r.FetchMissing, &r.Truncated,
		&r.CreatedAt, &r.LastSyncedAt, &r.LastError, &r.userID)
	return r, err
}

// fill adds the counts and the derived fields.
func (s *Service) fill(ctx context.Context, r *importRow) error {
	rows, err := s.pool.Query(ctx, `SELECT status, count(*)::int FROM playlist_import_tracks WHERE import_id = $1 GROUP BY status`, r.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			rows.Close()
			return err
		}
		r.Total += n
		switch st {
		case StatusPending:
			r.Counts.Pending = n
		case StatusMatched:
			r.Counts.Matched = n
		case StatusMissing:
			r.Counts.Missing = n
		case StatusQueued:
			r.Counts.Queued = n
		case StatusNotFound:
			r.Counts.NotFound = n
		case StatusRemoved:
			r.Counts.Removed = n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if err := s.pool.QueryRow(ctx, `
		SELECT count(DISTINCT release_group_mbid) FILTER (WHERE status = 'queued')::int,
		       count(DISTINCT release_group_mbid) FILTER (WHERE status = 'missing')::int
		  FROM playlist_import_tracks WHERE import_id = $1`, r.ID).Scan(&r.QueuedAlbums, &r.MissingAlbums); err != nil {
		return err
	}
	if p, ok := s.reg.Get(r.Provider); ok {
		r.ProviderName = p.Name()
	} else {
		r.ProviderName = r.Provider
	}
	r.Working = r.Counts.Pending > 0 || r.syncRequested
	if s.acq != nil && r.FetchMissing {
		ok, err := s.acq.CanFetch(ctx, r.userID)
		if err != nil {
			return err
		}
		r.CanFetch = ok
	}
	return nil
}

// Get returns one of the person's imports.
func (s *Service) Get(ctx context.Context, userID, id int64) (Import, error) {
	return s.one(ctx, selectImport+` WHERE i.id = $1 AND i.user_id = $2`, id, userID)
}

// ForPlaylist returns the import a playlist of the person came from.
func (s *Service) ForPlaylist(ctx context.Context, userID, playlistID int64) (Import, error) {
	return s.one(ctx, selectImport+` WHERE i.playlist_id = $1 AND i.user_id = $2`, playlistID, userID)
}

func (s *Service) one(ctx context.Context, q string, args ...any) (Import, error) {
	r, err := scanImport(s.pool.QueryRow(ctx, q, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Import{}, library.ErrNotFound
	}
	if err != nil {
		return Import{}, err
	}
	if err := s.fill(ctx, &r); err != nil {
		return Import{}, err
	}
	return r.Import, nil
}

// List returns the person's imports, newest first.
func (s *Service) List(ctx context.Context, userID int64) ([]Import, error) {
	rows, err := s.pool.Query(ctx, selectImport+` WHERE i.user_id = $1 ORDER BY i.id DESC`, userID)
	if err != nil {
		return nil, err
	}
	var all []importRow
	for rows.Next() {
		r, err := scanImport(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Import, 0, len(all))
	for i := range all {
		if err := s.fill(ctx, &all[i]); err != nil {
			return nil, err
		}
		out = append(out, all[i].Import)
	}
	return out, nil
}

// ReleaseGroup is the album MusicBrainz knows a missing song from.
type ReleaseGroup struct {
	MBID   string `json:"mbid"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Type   string `json:"type"`
}

// Track is one song of the source list with what became of it.
type Track struct {
	Position   int      `json:"position"`
	Title      string   `json:"title"`
	Artists    []string `json:"artists"`
	Album      string   `json:"album"`
	ISRC       string   `json:"isrc"`
	DurationMs int      `json:"durationMs"`
	Explicit   bool     `json:"explicit"`
	Status     string   `json:"status"`
	// SongID is the library song of a matched row.
	SongID *int64 `json:"songId"`
	// Inserted: the song is in the playlist; false while it waits for its place.
	Inserted bool `json:"inserted"`
	// ReleaseGroup is set for missing and queued rows: "Album wünschen" asks for it.
	ReleaseGroup *ReleaseGroup `json:"releaseGroup"`
}

// TrackPage is a page of the source list.
type TrackPage struct {
	Items []Track `json:"items"`
	Total int     `json:"total"`
}

// Tracks lists the source list of one of the person's imports in source order.
// status filters by state when not empty.
func (s *Service) Tracks(ctx context.Context, userID, id int64, status string, limit, offset int) (TrackPage, error) {
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM playlist_imports WHERE id = $1 AND user_id = $2`, id, userID).Scan(&n); err != nil {
		return TrackPage{}, err
	}
	if n == 0 {
		return TrackPage{}, library.ErrNotFound
	}
	// status may name several states, separated by commas.
	states := []string{}
	for _, st := range strings.Split(status, ",") {
		switch st {
		case "":
		case StatusPending, StatusMatched, StatusMissing, StatusQueued, StatusNotFound, StatusRemoved:
			states = append(states, st)
		default:
			return TrackPage{}, fmt.Errorf("%w: unknown status", library.ErrBadRequest)
		}
	}
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	page := TrackPage{Items: []Track{}}
	rows, err := s.pool.Query(ctx, `
		SELECT position, title, artists, album, isrc, duration_ms, explicit, status, song_id, inserted,
		       coalesce(release_group_mbid::text, ''), rg_title, rg_artist, rg_type, count(*) OVER()::int
		  FROM playlist_import_tracks
		 WHERE import_id = $1 AND (cardinality($2::text[]) = 0 OR status = ANY($2))
		 ORDER BY position LIMIT $3 OFFSET $4`, id, states, limit, offset)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var t Track
		var rg ReleaseGroup
		if err := rows.Scan(&t.Position, &t.Title, &t.Artists, &t.Album, &t.ISRC, &t.DurationMs, &t.Explicit, &t.Status, &t.SongID, &t.Inserted,
			&rg.MBID, &rg.Title, &rg.Artist, &rg.Type, &page.Total); err != nil {
			return page, err
		}
		if rg.MBID != "" && (t.Status == StatusMissing || t.Status == StatusQueued) {
			t.ReleaseGroup = &rg
		}
		page.Items = append(page.Items, t)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	if page.Total == 0 && offset > 0 {
		_ = s.pool.QueryRow(ctx, `SELECT count(*)::int FROM playlist_import_tracks WHERE import_id = $1 AND (cardinality($2::text[]) = 0 OR status = ANY($2))`, id, states).Scan(&page.Total)
	}
	return page, nil
}

// Update changes the switches of one of the person's imports; nil stays as it is.
func (s *Service) Update(ctx context.Context, userID, id int64, sync, fetchMissing *bool) error {
	var provider string
	err := s.pool.QueryRow(ctx, `SELECT provider FROM playlist_imports WHERE id = $1 AND user_id = $2`, id, userID).Scan(&provider)
	if errors.Is(err, pgx.ErrNoRows) {
		return library.ErrNotFound
	}
	if err != nil {
		return err
	}
	if sync != nil && *sync && provider == "file" {
		return ErrNoSync
	}
	if _, err := s.pool.Exec(ctx, `UPDATE playlist_imports SET sync = coalesce($3, sync), fetch_missing = coalesce($4, fetch_missing) WHERE id = $1 AND user_id = $2`,
		id, userID, sync, fetchMissing); err != nil {
		return err
	}
	s.Kick()
	return nil
}

// RequestSync asks the background job to read the source now and append new songs.
func (s *Service) RequestSync(ctx context.Context, userID, id int64) error {
	var provider string
	err := s.pool.QueryRow(ctx, `SELECT provider FROM playlist_imports WHERE id = $1 AND user_id = $2`, id, userID).Scan(&provider)
	if errors.Is(err, pgx.ErrNoRows) {
		return library.ErrNotFound
	}
	if err != nil {
		return err
	}
	if provider == "file" {
		return ErrNoSync
	}
	if _, err := s.pool.Exec(ctx, `UPDATE playlist_imports SET sync_requested = true WHERE id = $1`, id); err != nil {
		return err
	}
	s.Kick()
	return nil
}

// Detach forgets the import of a playlist; the playlist stays as it is.
func (s *Service) Detach(ctx context.Context, userID, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM playlist_imports WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return library.ErrNotFound
	}
	return nil
}

// safeImage keeps an address only if it is an https URL: it is shown in the
// web app as an image or link, so nothing else is passed on.
func safeImage(u string) string {
	if len(u) > 2048 || !strings.HasPrefix(u, "https://") || strings.ContainsAny(u, " \t\r\n\"'<>") {
		return ""
	}
	return u
}
