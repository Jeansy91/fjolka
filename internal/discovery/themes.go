package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/db"
	"github.com/jeansy91/fjolka/internal/library"
)

// Theme playlists: dynamic playlists for a theme ("Metal", "Kinderlieder").
// Kind "custom" is a theme a person typed, kind "genre" a ready-made one that
// Fjolka picks from the genres of the library. Both are made of the tracks
// that match the theme (see themes_match.go), ranked by the taste of the
// person, and made anew once a day.

// Kinds of theme playlists.
const (
	ThemeCustom = "custom"
	ThemeGenre  = "genre"
)

// Sizes and limits of theme playlists.
const (
	// MaxCustomThemes is how many themes of their own a person can have.
	MaxCustomThemes = 30
	themeSize       = 50
	// themeFillSize: tracks that fit less well only fill a playlist up to here;
	// a shorter playlist that fits is better than a full one with misfits.
	themeFillSize = 25
	maxForYou     = 8
	// minGenreCandidate: a genre needs this many tracks in the library to get
	// a ready-made playlist; minGenreTheme tracks must be found for it.
	minGenreCandidate = 25
	minGenreTheme     = 15
	// forYouTries is how many genres are built to find maxForYou playlists.
	forYouTries    = 10
	themePalettes  = 6
	maxThemeName   = 80
	maxThemeQuery  = 80
	themeKnownRows = 3000
	themeDiscRows  = 4000
	// themeAnchors is how many of the person's artists in the theme the
	// similarity bonus starts from.
	themeAnchors = 10
	// Diversity: at most this many tracks per artist and album; relaxed when
	// the theme is too small to fill a playlist otherwise.
	themeArtistMax, themeAlbumMax         = 3, 2
	themeArtistMaxRelaxed, themeAlbumRelx = 6, 4
	// themeRepeatPenalty is repeatPenalty for tracks of yesterday's playlist.
	themeRepeatPenalty = 0.2
)

// themeDiscoveryShare is the share of tracks the person never played per
// discovery range; themeKnownArtist lifts unplayed tracks of artists the
// person knows (low ranges), themeNewArtist unplayed tracks of artists they
// never played (high ranges).
var (
	themeDiscoveryShare = [MaxRange + 1]float64{0.10, 0.25, 0.40, 0.55, 0.70}
	themeKnownArtist    = [MaxRange + 1]float64{0.30, 0.25, 0.20, 0.10, 0.0}
	themeNewArtist      = [MaxRange + 1]float64{0.0, 0.0, 0.0, 0.10, 0.20}
)

var (
	// ErrNoMatch means no track of the library matches the theme.
	ErrNoMatch = errors.New("no track matches the theme")
	// ErrTooManyThemes means the person has MaxCustomThemes themes already.
	ErrTooManyThemes = errors.New("too many themes")
	// ErrThemeFixed means the action is for custom themes only.
	ErrThemeFixed = errors.New("ready-made playlists cannot be changed")
)

// Theme describes a theme playlist without its tracks.
type Theme struct {
	ID    int64  `json:"id"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Query string `json:"query"`
	// Terms are the genres it matched, best first.
	Terms      []string   `json:"terms"`
	Albums     []MixAlbum `json:"albums"`
	TrackCount int        `json:"trackCount"`
	DurationMS int64      `json:"durationMs"`
	// Palette picks the accent colour of the card (0..5), stable per theme.
	Palette int `json:"palette"`
	// Icon is the one to show: the one the person picked, else IconAuto.
	Icon string `json:"icon"`
	// IconAuto is the icon that fits the theme; IconChosen says that the
	// person picked one.
	IconAuto    string    `json:"iconAuto"`
	IconChosen  bool      `json:"iconChosen"`
	RangeUsed   int       `json:"rangeUsed"`
	RefreshedAt time.Time `json:"refreshedAt"`
}

// ThemeDetail is a theme playlist with its tracks and the reason for each.
type ThemeDetail struct {
	Theme
	Tracks []Pick `json:"tracks"`
}

// ThemeList is what the themes page shows.
type ThemeList struct {
	ForYou      []Theme           `json:"forYou"`
	Mine        []Theme           `json:"mine"`
	Suggestions []ThemeSuggestion `json:"suggestions"`
}

// forYouMark remembers that no ready-made playlist could be made for a person
// on a day with a range, so the page doesn't try again with every visit.
type forYouMark struct {
	day time.Time
	rng int
}

// ThemeChange is what to change of a custom theme; nil keeps the value. An
// empty Icon goes back to the icon that fits the theme.
type ThemeChange struct {
	Name, Icon *string
}

// themeRow is a stored theme playlist.
type themeRow struct {
	Theme
	key       string
	position  int
	albumIDs  []int64
	createdAt time.Time
}

// cleanQuery trims and collapses the typed theme; it must be 1 to 80 letters.
func cleanQuery(q string) (string, error) {
	q = strings.Join(strings.Fields(q), " ")
	if q == "" || utf8.RuneCountInString(q) > maxThemeQuery || len(words(q)) == 0 {
		return "", fmt.Errorf("%w: invalid theme", library.ErrBadRequest)
	}
	return q, nil
}

func cleanThemeName(n string) (string, error) {
	n = strings.Join(strings.Fields(n), " ")
	if utf8.RuneCountInString(n) > maxThemeName {
		return "", fmt.Errorf("%w: name too long", library.ErrBadRequest)
	}
	return n, nil
}

// palette is stable for a theme: it follows the catalogue key or the typed text.
func themePalette(key, query string) int {
	if key == "" {
		key = strings.Join(words(query), " ")
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return int(h.Sum32() % themePalettes)
}

// themeFor rebuilds the theme of a stored playlist.
func themeFor(key, query string) theme {
	if d, ok := themeByKey(key); ok {
		return themeFromDef(d, query)
	}
	return freeTheme(query)
}

func (e *Engine) themeLock(id int64) *sync.Mutex {
	e.themeMu.Lock()
	defer e.themeMu.Unlock()
	m := e.themeLocks[id]
	if m == nil {
		m = &sync.Mutex{}
		e.themeLocks[id] = m
	}
	return m
}

// themeFresh reports whether a playlist is from today and was made with this range.
func (e *Engine) themeFresh(at time.Time, usedRange, rng int) bool {
	return !at.Before(e.startOfToday()) && usedRange == rng
}

// ---- reading ----

// Themes returns the themes page: the ready-made playlists (made first when
// they are not from today), the person's own, and suggestions.
func (e *Engine) Themes(ctx context.Context, userID int64, rng int, lang string) (ThemeList, error) {
	rng = min(max(rng, 0), MaxRange)
	if err := e.ensureForYou(ctx, userID, rng, false); err != nil {
		return ThemeList{}, err
	}
	forYou, err := e.listThemes(ctx, userID, ThemeGenre, 0, lang)
	if err != nil {
		return ThemeList{}, err
	}
	mine, err := e.listThemes(ctx, userID, ThemeCustom, 0, lang)
	if err != nil {
		return ThemeList{}, err
	}
	sug, err := e.suggestThemes(ctx, lang)
	if err != nil {
		return ThemeList{}, err
	}
	return ThemeList{ForYou: forYou, Mine: mine, Suggestions: sug}, nil
}

// listThemes reads the stored themes of a kind (or one theme by id), the
// ready-made ones in their order, the person's own newest first.
func (e *Engine) listThemes(ctx context.Context, userID int64, kind string, id int64, lang string) ([]Theme, error) {
	rows, err := e.themeRows(ctx, e.pool, userID, kind, id)
	if err != nil {
		return nil, err
	}
	out := make([]Theme, 0, len(rows))
	var albumIDs []int64
	for _, r := range rows {
		albumIDs = append(albumIDs, r.albumIDs...)
	}
	covers := map[int64]MixAlbum{}
	if len(albumIDs) > 0 {
		al, err := e.pool.Query(ctx, `SELECT id, (cover_path IS NOT NULL OR art_path IS NOT NULL), art_rev FROM albums WHERE id = ANY($1)`, albumIDs)
		if err != nil {
			return nil, err
		}
		for al.Next() {
			var a MixAlbum
			if err := al.Scan(&a.ID, &a.HasCover, &a.CoverRev); err != nil {
				al.Close()
				return nil, err
			}
			covers[a.ID] = a
		}
		al.Close()
		if err := al.Err(); err != nil {
			return nil, err
		}
	}
	for _, r := range rows {
		t := r.Theme
		t.Albums = []MixAlbum{}
		for _, aid := range r.albumIDs {
			if a, ok := covers[aid]; ok {
				t.Albums = append(t.Albums, a)
			}
		}
		if r.Kind == ThemeGenre {
			if d, ok := themeByKey(r.key); ok {
				t.Name = d.Name(lang)
			}
		}
		out = append(out, t)
	}
	return out, nil
}

type queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// themeRows reads the stored rows with their track counts, without covers.
func (e *Engine) themeRows(ctx context.Context, q queryer, userID int64, kind string, id int64) ([]themeRow, error) {
	rows, err := q.Query(ctx, `
		SELECT p.id, p.kind, p.name, p.query, coalesce(p.theme_key, ''), p.terms, p.album_ids, p.range_used, p.position, p.created_at, p.refreshed_at, coalesce(p.icon, ''),
		       (SELECT count(*) FROM theme_tracks tt WHERE tt.theme_id = p.id AND `+library.NotDisliked("$1", "tt.track_id")+`)::int,
		       coalesce((SELECT sum(t.duration_ms) FROM theme_tracks tt JOIN tracks t ON t.id = tt.track_id
		                  WHERE tt.theme_id = p.id AND `+library.NotDisliked("$1", "tt.track_id")+`), 0)::bigint
		  FROM theme_playlists p
		 WHERE p.user_id = $1 AND ($2 = '' OR p.kind = $2) AND ($3 = 0 OR p.id = $3)
		 ORDER BY (p.kind = 'custom'), CASE WHEN p.kind = 'custom' THEN -p.id ELSE p.position END, p.id`, userID, kind, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []themeRow
	for rows.Next() {
		var r themeRow
		var icon string
		if err := rows.Scan(&r.ID, &r.Kind, &r.Name, &r.Query, &r.key, &r.Terms, &r.albumIDs, &r.RangeUsed, &r.position, &r.createdAt,
			&r.RefreshedAt, &icon, &r.TrackCount, &r.DurationMS); err != nil {
			return nil, err
		}
		if r.Terms == nil {
			r.Terms = []string{}
		}
		r.Palette = themePalette(r.key, r.Query)
		r.IconAuto = themeIcon(r.key, r.Query)
		r.Icon, r.IconChosen = r.IconAuto, icon != ""
		// A stored icon that is no longer offered falls back to the fitting one.
		if slices.Contains(ThemeIcons, icon) {
			r.Icon = icon
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ThemeDetail returns one theme with its tracks; it is made anew first when it
// is not from today or was made with another range. A theme of another person
// is not found.
func (e *Engine) ThemeDetail(ctx context.Context, userID, id int64, rng int, lang string) (ThemeDetail, error) {
	rng = min(max(rng, 0), MaxRange)
	if err := e.ensureTheme(ctx, userID, id, rng, false); err != nil {
		return ThemeDetail{}, err
	}
	return e.themeDetail(ctx, userID, id, lang)
}

// RefreshTheme makes the theme anew now.
func (e *Engine) RefreshTheme(ctx context.Context, userID, id int64, rng int, lang string) (ThemeDetail, error) {
	rng = min(max(rng, 0), MaxRange)
	if err := e.ensureTheme(ctx, userID, id, rng, true); err != nil {
		return ThemeDetail{}, err
	}
	return e.themeDetail(ctx, userID, id, lang)
}

func (e *Engine) themeDetail(ctx context.Context, userID, id int64, lang string) (ThemeDetail, error) {
	list, err := e.listThemes(ctx, userID, "", id, lang)
	if err != nil {
		return ThemeDetail{}, err
	}
	if len(list) == 0 {
		return ThemeDetail{}, library.ErrNotFound
	}
	d := ThemeDetail{Theme: list[0]}
	rows, err := e.pool.Query(ctx, `SELECT tt.track_id, tt.reason FROM theme_tracks tt
		 WHERE tt.theme_id = $1 AND `+library.NotDisliked("$2", "tt.track_id")+` ORDER BY tt.pos`, id, userID)
	if err != nil {
		return ThemeDetail{}, err
	}
	var ids []int64
	reasons := map[int64]Reason{}
	for rows.Next() {
		var tid int64
		var raw []byte
		if err := rows.Scan(&tid, &raw); err != nil {
			rows.Close()
			return ThemeDetail{}, err
		}
		var r Reason
		if err := json.Unmarshal(raw, &r); err != nil {
			rows.Close()
			return ThemeDetail{}, err
		}
		ids = append(ids, tid)
		reasons[tid] = r
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return ThemeDetail{}, err
	}
	tracks, err := e.lib.TracksByIDs(ctx, userID, ids)
	if err != nil {
		return ThemeDetail{}, err
	}
	byID := make(map[int64]library.Track, len(tracks))
	for _, t := range tracks {
		byID[t.ID] = t
	}
	d.Tracks = make([]Pick, 0, len(tracks))
	for _, id := range ids {
		if t, ok := byID[id]; ok {
			d.Tracks = append(d.Tracks, Pick{Track: t, Reason: reasons[id]})
		}
	}
	return d, nil
}

// ThemeSnapshot returns the name and the track IDs of a theme as they are now,
// for saving it as a normal playlist.
func (e *Engine) ThemeSnapshot(ctx context.Context, userID, id int64, lang string) (string, []int64, error) {
	list, err := e.listThemes(ctx, userID, "", id, lang)
	if err != nil {
		return "", nil, err
	}
	if len(list) == 0 {
		return "", nil, library.ErrNotFound
	}
	rows, err := e.pool.Query(ctx, `SELECT tt.track_id FROM theme_tracks tt
		 WHERE tt.theme_id = $1 AND `+library.NotDisliked("$2", "tt.track_id")+` ORDER BY tt.pos`, id, userID)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var tid int64
		if err := rows.Scan(&tid); err != nil {
			return "", nil, err
		}
		ids = append(ids, tid)
	}
	return list[0].Name, ids, rows.Err()
}

// ---- changing ----

// CreateTheme makes a theme playlist of the person's own from a typed theme.
// An empty name becomes the name of the catalogue theme or the typed text, an
// empty icon leaves it to the server. It returns ErrNoMatch when nothing in the
// library matches and ErrTooManyThemes at 30 themes.
func (e *Engine) CreateTheme(ctx context.Context, userID int64, rng int, query, name, icon, lang string) (ThemeDetail, error) {
	rng = min(max(rng, 0), MaxRange)
	query, err := cleanQuery(query)
	if err != nil {
		return ThemeDetail{}, err
	}
	if name, err = cleanThemeName(name); err != nil {
		return ThemeDetail{}, err
	}
	if err := checkThemeIcon(icon); err != nil {
		return ThemeDetail{}, err
	}
	th := resolveTheme(query)
	if name == "" {
		name = th.displayName(lang)
	}
	lock := e.themeLock(userID)
	lock.Lock()
	defer lock.Unlock()
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM theme_playlists WHERE user_id = $1 AND kind = 'custom'`, userID).Scan(&n); err != nil {
		return ThemeDetail{}, err
	}
	if n >= MaxCustomThemes {
		return ThemeDetail{}, ErrTooManyThemes
	}
	b, err := e.buildFor(ctx, userID, th, rng, nil, nil)
	if err != nil {
		return ThemeDetail{}, err
	}
	if b == nil {
		return ThemeDetail{}, ErrNoMatch
	}
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		return ThemeDetail{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := lockThemes(ctx, tx, userID); err != nil {
		return ThemeDetail{}, err
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM theme_playlists WHERE user_id = $1 AND kind = 'custom'`, userID).Scan(&n); err != nil {
		return ThemeDetail{}, err
	}
	if n >= MaxCustomThemes {
		return ThemeDetail{}, ErrTooManyThemes
	}
	var id int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO theme_playlists (user_id, kind, name, query, theme_key, range_used, icon)
		VALUES ($1, 'custom', $2, $3, nullif($4, ''), $5, nullif($6, '')) RETURNING id`, userID, name, query, th.Key, rng, icon).Scan(&id); err != nil {
		return ThemeDetail{}, err
	}
	if err := e.storeTheme(ctx, tx, id, b, rng); err != nil {
		return ThemeDetail{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ThemeDetail{}, err
	}
	return e.themeDetail(ctx, userID, id, lang)
}

// UpdateTheme changes the name and the icon of a custom theme. Everything is
// checked before anything is written.
func (e *Engine) UpdateTheme(ctx context.Context, userID, id int64, change ThemeChange, lang string) (Theme, error) {
	if change.Name == nil && change.Icon == nil {
		return Theme{}, fmt.Errorf("%w: nothing to change", library.ErrBadRequest)
	}
	if change.Name != nil {
		name, err := cleanThemeName(*change.Name)
		if err != nil {
			return Theme{}, err
		}
		if name == "" {
			return Theme{}, fmt.Errorf("%w: name is empty", library.ErrBadRequest)
		}
		change.Name = &name
	}
	if change.Icon != nil {
		if err := checkThemeIcon(*change.Icon); err != nil {
			return Theme{}, err
		}
	}
	var kind string
	err := e.pool.QueryRow(ctx, `SELECT kind FROM theme_playlists WHERE id = $1 AND user_id = $2`, id, userID).Scan(&kind)
	if err != nil {
		return Theme{}, notFound(err)
	}
	if kind != ThemeCustom {
		return Theme{}, ErrThemeFixed
	}
	if _, err := e.pool.Exec(ctx, `
		UPDATE theme_playlists
		   SET name = coalesce($3::text, name),
		       icon = CASE WHEN $4::text IS NULL THEN icon ELSE nullif($4::text, '') END
		 WHERE id = $1 AND user_id = $2`, id, userID, change.Name, change.Icon); err != nil {
		return Theme{}, err
	}
	return e.oneTheme(ctx, userID, id, lang)
}

func (e *Engine) oneTheme(ctx context.Context, userID, id int64, lang string) (Theme, error) {
	list, err := e.listThemes(ctx, userID, "", id, lang)
	if err != nil {
		return Theme{}, err
	}
	if len(list) == 0 {
		return Theme{}, library.ErrNotFound
	}
	return list[0], nil
}

// DeleteTheme removes a custom theme.
func (e *Engine) DeleteTheme(ctx context.Context, userID, id int64) error {
	var kind string
	err := e.pool.QueryRow(ctx, `SELECT kind FROM theme_playlists WHERE id = $1 AND user_id = $2`, id, userID).Scan(&kind)
	if err != nil {
		return notFound(err)
	}
	if kind != ThemeCustom {
		return ErrThemeFixed
	}
	_, err = e.pool.Exec(ctx, `DELETE FROM theme_playlists WHERE id = $1 AND user_id = $2`, id, userID)
	return err
}

// KeepTheme turns a ready-made playlist into a theme of the person's own: a
// copy with the same query and the tracks it has now, which is then made anew
// every day like any custom theme and no longer replaced.
func (e *Engine) KeepTheme(ctx context.Context, userID, id int64, lang string) (Theme, error) {
	lock := e.themeLock(userID)
	lock.Lock()
	defer lock.Unlock()
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		return Theme{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := lockThemes(ctx, tx, userID); err != nil {
		return Theme{}, err
	}
	rows, err := e.themeRows(ctx, tx, userID, "", id)
	if err != nil {
		return Theme{}, err
	}
	if len(rows) == 0 {
		return Theme{}, library.ErrNotFound
	}
	r := rows[0]
	if r.Kind != ThemeGenre {
		return Theme{}, ErrThemeFixed
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM theme_playlists WHERE user_id = $1 AND kind = 'custom'`, userID).Scan(&n); err != nil {
		return Theme{}, err
	}
	if n >= MaxCustomThemes {
		return Theme{}, ErrTooManyThemes
	}
	name := r.Name
	if d, ok := themeByKey(r.key); ok {
		name = d.Name(lang)
	}
	var nid int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO theme_playlists (user_id, kind, name, query, theme_key, terms, album_ids, range_used, refreshed_at)
		SELECT user_id, 'custom', $2, query, theme_key, terms, album_ids, range_used, refreshed_at FROM theme_playlists WHERE id = $1
		RETURNING id`, id, name).Scan(&nid); err != nil {
		return Theme{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO theme_tracks (theme_id, pos, track_id, reason) SELECT $2, pos, track_id, reason FROM theme_tracks WHERE theme_id = $1`, id, nid); err != nil {
		return Theme{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Theme{}, err
	}
	return e.oneTheme(ctx, userID, nid, lang)
}

func lockThemes(ctx context.Context, tx pgx.Tx, userID int64) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::int, $2::int)`, db.ThemeLockClass, int32(userID&math.MaxInt32))
	return err
}

// ---- generation ----

// ensureTheme makes the theme anew when it is stale (or force is set). A theme
// that now matches nothing keeps its tracks.
func (e *Engine) ensureTheme(ctx context.Context, userID, id int64, rng int, force bool) error {
	read := func() (themeRow, error) {
		rows, err := e.themeRows(ctx, e.pool, userID, "", id)
		if err != nil {
			return themeRow{}, err
		}
		if len(rows) == 0 {
			return themeRow{}, library.ErrNotFound
		}
		return rows[0], nil
	}
	r, err := read()
	if err != nil {
		return err
	}
	if !force && e.themeFresh(r.RefreshedAt, r.RangeUsed, rng) {
		return nil
	}
	lock := e.themeLock(userID)
	lock.Lock()
	defer lock.Unlock()
	if r, err = read(); err != nil {
		return err
	}
	if !force && e.themeFresh(r.RefreshedAt, r.RangeUsed, rng) {
		return nil
	}
	prev, err := e.themeTrackIDs(ctx, id)
	if err != nil {
		return err
	}
	// A ready-made playlist shares its artists with the other ones.
	var adjust func(*tcand) float64
	if r.Kind == ThemeGenre {
		inThemes, err := e.forYouArtists(ctx, userID, id)
		if err != nil {
			return err
		}
		adjust = sharedArtists(inThemes)
	}
	b, err := e.buildFor(ctx, userID, themeFor(r.key, r.Query), rng, prev, adjust)
	if err != nil {
		return err
	}
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := lockThemes(ctx, tx, userID); err != nil {
		return err
	}
	if b == nil {
		if _, err := tx.Exec(ctx, `UPDATE theme_playlists SET refreshed_at = $2, range_used = $3 WHERE id = $1`, id, e.now(), rng); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if err := e.storeTheme(ctx, tx, id, b, rng); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (e *Engine) themeTrackIDs(ctx context.Context, id int64) ([]int64, error) {
	rows, err := e.pool.Query(ctx, `SELECT track_id FROM theme_tracks WHERE theme_id = $1 ORDER BY pos`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var tid int64
		if err := rows.Scan(&tid); err != nil {
			return nil, err
		}
		out = append(out, tid)
	}
	return out, rows.Err()
}

// storeTheme replaces the tracks of a theme and updates its description.
func (e *Engine) storeTheme(ctx context.Context, tx pgx.Tx, id int64, b *themeBuild, rng int) error {
	if _, err := tx.Exec(ctx, `
		UPDATE theme_playlists SET terms = $2, album_ids = $3, range_used = $4, refreshed_at = $5 WHERE id = $1`,
		id, b.terms, b.albums, rng, e.now()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM theme_tracks WHERE theme_id = $1`, id); err != nil {
		return err
	}
	tids := make([]int64, len(b.picks))
	reasons := make([]string, len(b.picks))
	for j, p := range b.picks {
		tids[j] = p.Track.ID
		raw, _ := json.Marshal(p.Reason)
		reasons[j] = string(raw)
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO theme_tracks (theme_id, pos, track_id, reason)
		SELECT $1, (u.ord - 1)::smallint, u.t, u.r::jsonb
		  FROM unnest($2::bigint[], $3::text[]) WITH ORDINALITY AS u(t, r, ord)`, id, tids, reasons)
	return err
}

// themeBuild is a generated theme playlist before it is stored.
type themeBuild struct {
	picks  []Pick
	albums []int64
	terms  []string
}

// buildFor matches the theme against the current genre vocabulary and builds
// the playlist; nil if nothing matches.
func (e *Engine) buildFor(ctx context.Context, userID int64, th theme, rng int, prev []int64, adjust func(*tcand) float64) (*themeBuild, error) {
	v, err := e.loadVocab(ctx)
	if err != nil {
		return nil, err
	}
	return e.buildTheme(ctx, userID, th, v.match(th), rng, prev, adjust)
}

// tcand is a track of a theme with what the ranking needs.
type tcand struct {
	*cand
	albumID int64
	theme   float64 // how well the track fits the theme, minThemeFit..1
	label   string  // the matched genre, for the reason
	skips   int
	bonus   float64 // similarity to the person's artists of the theme
	known   bool    // liked or played
	demoted bool    // taken only after the fitting tracks, like a weak fit
}

// themeCands are the tracks of a theme before the choice.
type themeCands struct {
	th          theme
	gm          *genreMatch
	known, disc []*tcand
}

// buildTheme ranks the tracks of the theme for the person and picks up to 50.
func (e *Engine) buildTheme(ctx context.Context, userID int64, th theme, gm *genreMatch, rng int, prev []int64, adjust func(*tcand) float64) (*themeBuild, error) {
	c, err := e.gatherTheme(ctx, userID, th, gm)
	if err != nil || c == nil {
		return nil, err
	}
	return e.pickTheme(ctx, userID, c, rng, prev, adjust)
}

// gatherTheme reads the tracks of the theme; nil if there are none.
func (e *Engine) gatherTheme(ctx context.Context, userID int64, th theme, gm *genreMatch) (*themeCands, error) {
	if !gm.selective(th) {
		return nil, nil
	}
	dis, err := e.loadDislikes(ctx, userID)
	if err != nil {
		return nil, err
	}
	known, err := e.themeCandidates(ctx, userID, th, gm, dis, true, themeKnownRows)
	if err != nil {
		return nil, err
	}
	disc, err := e.themeCandidates(ctx, userID, th, gm, dis, false, themeDiscRows)
	if err != nil {
		return nil, err
	}
	if known, disc, err = e.dropThemeInterludes(ctx, known, disc); err != nil {
		return nil, err
	}
	if len(known)+len(disc) == 0 {
		return nil, nil
	}
	if err := e.themeBonus(ctx, known, disc); err != nil {
		return nil, err
	}
	return &themeCands{th: th, gm: gm, known: known, disc: disc}, nil
}

// pickTheme ranks the gathered tracks and picks the playlist. adjust, if not
// nil, returns a further penalty of a track and may demote it.
func (e *Engine) pickTheme(ctx context.Context, userID int64, tc *themeCands, rng int, prev []int64, adjust func(*tcand) float64) (*themeBuild, error) {
	th, gm, known, disc := tc.th, tc.gm, tc.known, tc.disc
	recent := map[int64]bool{}
	for _, id := range prev {
		recent[id] = true
	}
	now := e.now()
	for _, c := range known {
		c.score = themeKnownKey(c, e.jitter(), now) - penaltyIf(recent[c.id], themeRepeatPenalty)
	}
	for _, c := range disc {
		c.score = themeDiscoveryKey(c, rng, e.jitter(), now) - penaltyIf(recent[c.id], themeRepeatPenalty)
	}
	if adjust != nil {
		for _, l := range [][]*tcand{known, disc} {
			for _, c := range l {
				c.score -= adjust(c)
			}
		}
	}
	byScore := func(l []*tcand) {
		sort.Slice(l, func(i, j int) bool {
			if l[i].score != l[j].score {
				return l[i].score > l[j].score
			}
			return l[i].id < l[j].id
		})
	}
	byScore(known)
	byScore(disc)

	size := min(themeSize, len(known)+len(disc))
	nDisc := int(math.Round(float64(themeSize) * themeDiscoveryShare[rng]))
	nKnown := themeSize - nDisc
	chosen := pickThemeTracks(known, disc, nKnown, nDisc, size)
	if chosen.len() == 0 {
		return nil, nil
	}

	// The sequencer spreads both pools evenly over the playlist and keeps the
	// artists apart.
	byID := map[int64]*tcand{}
	var pools []pool
	for _, l := range [][]*tcand{chosen.known, chosen.disc} {
		p := pool{quota: len(l)}
		for i, c := range l {
			c.score = 1 - (float64(i)+0.5)/float64(len(l)) + 0.04*e.jitter()
			p.cands = append(p.cands, c.cand)
			byID[c.id] = c
		}
		pools = append(pools, p)
	}
	order := e.sequence(&seedCtx{kind: KindCluster}, Options{Limit: chosen.len()}, nil, pools...)

	ids := make([]int64, len(order))
	for i, c := range order {
		ids[i] = c.id
	}
	tracks, err := e.lib.TracksByIDs(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	trackByID := make(map[int64]library.Track, len(tracks))
	for _, t := range tracks {
		trackByID[t.ID] = t
	}
	via := map[int64]string{}
	var viaIDs []int64
	for _, c := range order {
		if v := byID[c.id].via; v != 0 {
			viaIDs = append(viaIDs, v)
		}
	}
	if len(viaIDs) > 0 {
		rows, err := e.pool.Query(ctx, `SELECT id, name FROM artists WHERE id = ANY($1)`, viaIDs)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var n string
			if err := rows.Scan(&id, &n); err != nil {
				rows.Close()
				return nil, err
			}
			via[id] = n
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	b := &themeBuild{}
	for _, c := range order {
		t, ok := trackByID[c.id]
		if !ok {
			continue // deleted meanwhile
		}
		b.picks = append(b.picks, Pick{Track: t, Reason: themeReason(byID[c.id], rng, via)})
	}
	if len(b.picks) == 0 {
		return nil, nil
	}
	b.albums = collage(b.picks)
	for _, t := range gm.topLabels(maxThemeTerms) {
		b.terms = append(b.terms, t.Label)
	}
	if len(b.terms) == 0 && th.YearFrom > 0 {
		b.terms = []string{decadeLabel(th)}
	}
	if b.terms == nil {
		b.terms = []string{}
	}
	return b, nil
}

func penaltyIf(yes bool, p float64) float64 {
	if yes {
		return p
	}
	return 0
}

// themeCommon are the penalties both pools share: played a moment ago, skipped
// lately, or skipped more often than played.
func themeCommon(c *tcand, now time.Time) float64 {
	p := 0.0
	if c.last != nil && now.Sub(*c.last) < recentPlayWindow {
		p += penaltyRecentPlay
	}
	if c.recentSkip {
		p += penaltyRecentSkip
	}
	p += 0.25 * float64(min(c.skips, 3))
	if c.skips > c.plays && c.skips > 0 {
		p += 0.3
	}
	return p
}

// themeKnownKey ranks the tracks the person knows: liked and often played
// first, then how well they fit the theme.
func themeKnownKey(c *tcand, jitter float64, now time.Time) float64 {
	aff := 0.0
	if c.liked {
		aff += 0.5
	}
	aff += 0.3 * (1 - math.Exp(-float64(c.plays)/trackPlayHalf))
	aff += 0.2 * (1 - math.Exp(-(float64(c.artistPlays)/artistPlayHalf + float64(c.artistLikes)/2)))
	return 0.45*aff + 0.45*c.theme + 0.1*c.bonus + 0.15*jitter - themeCommon(c, now) - c.penalty
}

// themeDiscoveryKey ranks the tracks the person never played: how well they
// fit the theme, how close their artist is to the person's artists of the
// theme, and, depending on the range, whether the artist is a known one (low
// ranges) or a new one (high ranges).
func themeDiscoveryKey(c *tcand, rng int, jitter float64, now time.Time) float64 {
	k := 0.45*c.theme + 0.4*c.bonus + 0.2*jitter - themeCommon(c, now) - c.penalty
	if c.artistPlays > 0 || c.artistLikes > 0 {
		k += themeKnownArtist[rng]
	} else if c.penalty == 0 { // no net dislikes
		k += themeNewArtist[rng]
	}
	return k
}

// themePicked is the choice, by pool, best first.
type themePicked struct{ known, disc []*tcand }

func (p themePicked) len() int { return len(p.known) + len(p.disc) }

// pickThemeTracks takes nKnown tracks of the pool of known tracks and nDisc of
// the others, best first, at most 3 per artist and 2 per album; what one pool
// can't fill the other does, and a theme too small for that rule gets it
// relaxed (6 and 4). All of this happens first with the tracks that fit well
// (from goodThemeFit on, not demoted), up to size tracks. Only when there are
// fewer than themeFillSize of them, the others fill up to that many, in the
// same way and with the pools in the same proportion.
func pickThemeTracks(known, disc []*tcand, nKnown, nDisc, size int) themePicked {
	var out themePicked
	artists, albums := map[int64]int{}, map[int64]int{}
	taken := map[int64]bool{}
	fitting, limit := true, size
	take := func(l []*tcand, n, maxArtist, maxAlbum int, into *[]*tcand) {
		for _, c := range l {
			if n <= 0 || out.len() >= limit {
				return
			}
			if (c.theme >= goodThemeFit && !c.demoted) != fitting ||
				taken[c.id] || artists[c.artistID] >= maxArtist || albums[c.albumID] >= maxAlbum {
				continue
			}
			taken[c.id] = true
			artists[c.artistID]++
			albums[c.albumID]++
			*into = append(*into, c)
			n--
		}
	}
	for _, fitting = range []bool{true, false} {
		if !fitting {
			limit = min(size, themeFillSize)
		}
		if out.len() >= limit {
			break
		}
		take(known, nKnown*limit/size-len(out.known), themeArtistMax, themeAlbumMax, &out.known)
		take(disc, nDisc*limit/size-len(out.disc), themeArtistMax, themeAlbumMax, &out.disc)
		// What is missing comes from whichever pool has more, best of both first.
		for _, caps := range [][2]int{{themeArtistMax, themeAlbumMax}, {themeArtistMaxRelaxed, themeAlbumRelx}} {
			if out.len() >= limit {
				break
			}
			take(known, size, caps[0], caps[1], &out.known)
			take(disc, size, caps[0], caps[1], &out.disc)
		}
	}
	return out
}

// themeSignals selects the tracks of a theme with what the person did with
// them. $9 user, $10 now, $11 half life in days, $12 window in days, $13
// whether to select the tracks the person knows (liked or played) or the
// others, $14 seed that varies the sample of the others (the fitting ones
// first), $15 row limit, $16 disliked tracks, left out.
var themeSignals = `
	WITH pl AS (
	  SELECT track_id, count(*) FILTER (WHERE NOT skipped)::int AS plays, count(*) FILTER (WHERE skipped)::int AS skips,
	         max(started_at) AS last,
	         coalesce(bool_or(skipped AND started_at > $10::timestamptz - interval '30 days'), false) AS recent_skip,
	         coalesce(sum(power(0.5, extract(epoch FROM $10::timestamptz - started_at) / 86400.0 / $11::float8))
	                  FILTER (WHERE NOT skipped AND started_at > $10::timestamptz - make_interval(days => $12::int)), 0)::float8 AS w
	    FROM plays WHERE user_id = $9 AND track_id IS NOT NULL GROUP BY track_id),
	apl AS (SELECT t2.artist_id, count(*)::int AS n FROM plays p JOIN tracks t2 ON t2.id = p.track_id
	         WHERE p.user_id = $9 AND NOT p.skipped GROUP BY t2.artist_id),
	alk AS (SELECT t2.artist_id, count(*)::int AS n FROM likes l JOIN tracks t2 ON t2.id = l.track_id
	         WHERE l.user_id = $9 GROUP BY t2.artist_id)
	SELECT t.id, t.artist_id, t.album_id, ` + themeScore + ` AS score, coalesce(lower(t.genre), ''), coalesce(lower(al.genre), ''),
	       lk.track_id IS NOT NULL AS liked, coalesce(pl.plays, 0), coalesce(pl.skips, 0), pl.last, coalesce(pl.recent_skip, false),
	       coalesce(apl.n, 0), coalesce(alk.n, 0), ar.credit_ids` + themeJoin + `
	  JOIN artists ar ON ar.id = t.artist_id
	  LEFT JOIN likes lk ON lk.user_id = $9 AND lk.track_id = t.id
	  LEFT JOIN pl ON pl.track_id = t.id
	  LEFT JOIN apl ON apl.artist_id = t.artist_id
	  LEFT JOIN alk ON alk.artist_id = t.artist_id` + themeWhere + `
	   AND ((lk.track_id IS NOT NULL OR coalesce(pl.plays, 0) > 0) = $13::boolean)
	   AND t.id <> ALL($16::bigint[])
	 ORDER BY CASE WHEN $13::boolean THEN coalesce(pl.w, 0) + CASE WHEN lk.track_id IS NOT NULL THEN 3 ELSE 0 END ELSE (` + themeScore + ` >= ` + strconv.FormatFloat(goodThemeFit, 'g', -1, 64) + `)::int END DESC,
	          CASE WHEN $13::boolean THEN t.id ELSE hashtext(t.id::text || $14::text) END
	 LIMIT $15`

// themeCandidates reads the known (or the other) tracks of the theme.
func (e *Engine) themeCandidates(ctx context.Context, userID int64, th theme, gm *genreMatch, dis *dislikes, known bool, limit int) ([]*tcand, error) {
	now := e.now()
	args := append(gm.args(th), userID, now, tasteHalfLife, tasteWindowDays, known, now.Format("2006-01-02"), limit, dis.ids)
	rows, err := e.pool.Query(ctx, themeSignals, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*tcand
	for rows.Next() {
		c := &tcand{cand: &cand{}}
		var tg, ag string
		if err := rows.Scan(&c.id, &c.artistID, &c.albumID, &c.theme, &tg, &ag, &c.liked, &c.plays, &c.skips, &c.last, &c.recentSkip,
			&c.artistPlays, &c.artistLikes, &c.credits); err != nil {
			return nil, err
		}
		c.known = known
		c.penalty = dis.artistPenalty(c.artistID)
		switch {
		case gm.rawLabel[tg] != "":
			c.label = gm.rawLabel[tg]
		case gm.rawLabel[ag] != "":
			c.label = gm.rawLabel[ag]
		default:
			c.label = gm.artistLabel[c.artistID]
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// themeBonus gives the tracks a bonus for artists similar to the person's
// artists of the theme (liked and played most): the best similarity to one of
// the top ten, weighted by how much the person listens to that one.
func (e *Engine) themeBonus(ctx context.Context, lists ...[]*tcand) error {
	weight := map[int64]float64{}
	liked := map[int64]bool{}
	for _, l := range lists {
		for _, c := range l {
			if c.known {
				weight[c.artistID] += float64(c.plays)
				if c.liked {
					weight[c.artistID] += likeWeight
					liked[c.artistID] = true
				}
			}
		}
	}
	type anchor struct {
		id int64
		w  float64
	}
	var anchors []anchor
	for id, w := range weight {
		if w > 0 {
			anchors = append(anchors, anchor{id, w})
		}
	}
	if len(anchors) == 0 {
		return nil
	}
	sort.Slice(anchors, func(i, j int) bool {
		if anchors[i].w != anchors[j].w {
			return anchors[i].w > anchors[j].w
		}
		return anchors[i].id < anchors[j].id
	})
	anchors = anchors[:min(len(anchors), themeAnchors)]
	ids := make([]int64, len(anchors))
	for i, a := range anchors {
		ids[i] = a.id
	}
	edges, err := e.artistEdges(ctx, ids)
	if err != nil {
		return err
	}
	top := anchors[0].w
	best := map[int64]float64{}
	from := map[int64]int64{}
	for _, a := range anchors {
		rel := 0.5 + 0.5*a.w/top
		for b, ed := range edges[a.id] {
			if v := edgeNorm(ed.sum) * rel; v > best[b] || v == best[b] && a.id < from[b] {
				best[b], from[b] = v, a.id
			}
		}
	}
	for _, l := range lists {
		for _, c := range l {
			if v, ok := best[c.artistID]; ok {
				c.bonus, c.via = v, from[c.artistID]
			}
		}
	}
	return nil
}

// themeReason says why a track is in the playlist: liked and often played
// first; for new tracks the similar artist, the genre, or that it is new.
func themeReason(c *tcand, rng int, via map[int64]string) Reason {
	switch {
	case c.liked:
		return Reason{Code: ReasonLiked}
	case c.plays >= 5:
		return Reason{Code: ReasonOftenPlayed}
	case c.plays == 0 && c.artistPlays == 0 && c.artistLikes == 0 && c.penalty == 0 && rng >= 3:
		return Reason{Code: ReasonNewToYou}
	case c.plays == 0 && c.bonus >= 0.3 && c.via != 0 && via[c.via] != "":
		return Reason{Code: ReasonSimilarArtist, ArtistID: c.via, ArtistName: via[c.via]}
	case c.label != "":
		return Reason{Code: ReasonGenre, Genre: c.label}
	case c.plays == 0:
		return Reason{Code: ReasonNewToYou}
	}
	return Reason{Code: ReasonLibrary}
}
