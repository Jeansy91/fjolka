package playlistimport

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

// Errors of the manual search of a gap.
var (
	// ErrOffline means MusicBrainz lookups are switched off.
	ErrOffline = errors.New("online lookups are switched off")
	// ErrMBBusy means MusicBrainz stayed busy through all retries.
	ErrMBBusy = errors.New("musicbrainz is busy, try again later")
	// ErrLookupFailed means MusicBrainz could not be asked.
	ErrLookupFailed = errors.New("the lookup at musicbrainz failed")
	// ErrNotEditable means the row is in a state that can't be changed by hand.
	ErrNotEditable = errors.New("the song of the list is in place already")
	// ErrRecordingNotFound means MusicBrainz has no such recording.
	ErrRecordingNotFound = errors.New("recording not found")
	// ErrGroupMismatch means the album is not one the recording appears on.
	ErrGroupMismatch = errors.New("the recording is not on this album")
)

const (
	maxLibraryCandidates  = 8
	maxRecordings         = 10
	maxGroupsPerRecording = 15
	candidateTTL          = 7 * 24 * time.Hour
)

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// IsMBID tells whether s is a lower-case UUID.
func IsMBID(s string) bool { return uuidRe.MatchString(s) }

// candGroup is an album a recording appears on, as the cache keeps it.
type candGroup struct {
	Album    acquisition.Album `json:"album"`
	Tier     int               `json:"tier"`
	Explicit bool              `json:"explicit"`
	Clean    bool              `json:"clean"`
	Date     string            `json:"date"`
}

// candRec is a recording with its albums, as the cache keeps it.
type candRec struct {
	MBID       string      `json:"mbid"`
	Title      string      `json:"title"`
	Artist     string      `json:"artist"`
	ArtistMBID *string     `json:"artistMbid"`
	LengthMs   int         `json:"lengthMs"`
	Groups     []candGroup `json:"groups"`
}

// candRecOf summarises a search hit: every album (release group) it appears
// on, once, ordered like recInfoOf picks: clean editions last, official album
// before single before the rest, explicit first, then the earliest.
func candRecOf(r musicbrainz.Recording) candRec {
	c := candRec{MBID: strings.ToLower(r.ID), Title: r.Title, Artist: musicbrainz.CreditName(r.ArtistCredit), LengthMs: r.Length}
	if len(r.ArtistCredit) > 0 && r.ArtistCredit[0].Artist.ID != "" {
		id := strings.ToLower(r.ArtistCredit[0].Artist.ID)
		c.ArtistMBID = &id
	}
	at := map[string]int{}
	for _, rel := range r.Releases {
		if rel.ReleaseGroup.ID == "" {
			continue
		}
		g := rel.ReleaseGroup
		if len(g.ArtistCredit) == 0 {
			g.ArtistCredit = r.ArtistCredit
		}
		if g.FirstReleaseDate == "" {
			g.FirstReleaseDate = cmp.Or(rel.Date, r.FirstReleaseDate)
		}
		clean, explicit := cleanEdition.MatchString(rel.Disambiguation), explicitEdition.MatchString(rel.Disambiguation)
		tier := acquisition.ReleaseTier(rel)
		id := strings.ToLower(g.ID)
		if i, ok := at[id]; ok {
			cg := &c.Groups[i]
			cg.Tier = min(cg.Tier, tier)
			cg.Explicit = cg.Explicit || explicit
			cg.Clean = cg.Clean && clean
			if rel.Date != "" && (cg.Date == "" || rel.Date < cg.Date) {
				cg.Date = rel.Date
			}
			continue
		}
		at[id] = len(c.Groups)
		c.Groups = append(c.Groups, candGroup{Album: acquisition.AlbumOfGroup(g), Tier: tier, Explicit: explicit, Clean: clean, Date: rel.Date})
	}
	slices.SortStableFunc(c.Groups, func(a, b candGroup) int {
		if a.Clean != b.Clean {
			if a.Clean {
				return 1
			}
			return -1
		}
		if x := cmp.Compare(a.Tier, b.Tier); x != 0 {
			return x
		}
		if a.Explicit != b.Explicit {
			if a.Explicit {
				return -1
			}
			return 1
		}
		switch {
		case a.Date == b.Date:
			return 0
		case a.Date == "":
			return 1
		case b.Date == "":
			return -1
		}
		return cmp.Compare(a.Date, b.Date)
	})
	if len(c.Groups) > maxGroupsPerRecording {
		c.Groups = c.Groups[:maxGroupsPerRecording]
	}
	return c
}

func (s *Service) candGet(ctx context.Context, key string, v any) (bool, error) {
	var raw []byte
	var at time.Time
	err := s.pool.QueryRow(ctx, `SELECT result, fetched_at FROM playlist_import_lookups WHERE key = $1`, key).Scan(&raw, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if s.now().Sub(at) > candidateTTL || json.Unmarshal(raw, v) != nil {
		return false, nil
	}
	return true, nil
}

func (s *Service) candPut(ctx context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO playlist_import_lookups (key, result, fetched_at) VALUES ($1, $2, $3)
		ON CONFLICT (key) DO UPDATE SET result = excluded.result, fetched_at = excluded.fetched_at`, key, raw, s.now())
	return err
}

// mbError turns a failed MusicBrainz call of a manual search into an error with a meaning.
func (s *Service) mbError(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, musicbrainz.ErrUnavailable):
		return ErrMBBusy
	}
	s.log.Warn("musicbrainz search for a playlist import failed", "err", err.Error())
	return ErrLookupFailed
}

// searchRecordings finds recordings by free text, from the cache or MusicBrainz.
func (s *Service) searchRecordings(ctx context.Context, q string) ([]candRec, error) {
	key := "cand:" + textnorm.Fold(q)
	var recs []candRec
	if ok, err := s.candGet(ctx, key, &recs); err != nil || ok {
		return recs, err
	}
	if !s.online || s.mb == nil {
		return nil, ErrOffline
	}
	hits, err := s.mb.SearchRecordings(ctx, acquisition.SearchQuery(q, "recording", "artist"), maxRecordings)
	if err != nil {
		if errors.Is(err, musicbrainz.ErrNotFound) {
			return []candRec{}, nil
		}
		return nil, s.mbError(ctx, err)
	}
	recs = []candRec{}
	seen := map[string]bool{}
	for _, h := range hits {
		c := candRecOf(h)
		if !IsMBID(c.MBID) || seen[c.MBID] {
			continue
		}
		seen[c.MBID] = true
		recs = append(recs, c)
	}
	if len(recs) > 0 {
		if err := s.candPut(ctx, key, recs); err != nil {
			return nil, err
		}
		for _, c := range recs {
			if err := s.candPut(ctx, "recid:"+c.MBID, c); err != nil {
				return nil, err
			}
		}
	}
	return recs, nil
}

// recordingByID returns one recording with its albums, from the cache or MusicBrainz.
func (s *Service) recordingByID(ctx context.Context, mbid string) (candRec, error) {
	var c candRec
	if ok, err := s.candGet(ctx, "recid:"+mbid, &c); err != nil || ok {
		return c, err
	}
	if !s.online || s.mb == nil {
		return c, ErrOffline
	}
	hits, err := s.mb.SearchRecordings(ctx, "rid:"+mbid, 1)
	if err != nil {
		if errors.Is(err, musicbrainz.ErrNotFound) {
			return c, ErrRecordingNotFound
		}
		return c, s.mbError(ctx, err)
	}
	for _, h := range hits {
		if strings.EqualFold(h.ID, mbid) {
			c = candRecOf(h)
			return c, s.candPut(ctx, "recid:"+mbid, c)
		}
	}
	return c, ErrRecordingNotFound
}

// LibrarySong is a song of the library that may be the source song.
type LibrarySong struct {
	SongID     int64  `json:"songId"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	Album      string `json:"album"`
	AlbumID    int64  `json:"albumId"`
	DurationMs int    `json:"durationMs"`
	HasCover   bool   `json:"hasCover"`
	CoverRev   int    `json:"coverRev"`
}

// CandidateGroup is an album a recording appears on.
type CandidateGroup struct {
	MBID           string   `json:"mbid"`
	Title          string   `json:"title"`
	Artist         string   `json:"artist"`
	ArtistMBID     *string  `json:"artistMbid"`
	PrimaryType    string   `json:"primaryType"`
	SecondaryTypes []string `json:"secondaryTypes"`
	Year           *int     `json:"year"`
	Explicit       bool     `json:"explicit"`
	Clean          bool     `json:"clean"`
	// Status is none, library, wanted or requested.
	Status string `json:"status"`
	// AlbumID is the library album of a group that is in the library.
	AlbumID *int64 `json:"albumId"`
	// Current: the row is assigned to this album now.
	Current bool `json:"current"`
}

// CandidateRecording is a MusicBrainz recording with the albums it is on.
type CandidateRecording struct {
	MBID     string           `json:"mbid"`
	Title    string           `json:"title"`
	Artist   string           `json:"artist"`
	LengthMs int              `json:"lengthMs"`
	Groups   []CandidateGroup `json:"groups"`
}

// CurrentGroup is the album a row is assigned to.
type CurrentGroup struct {
	MBID   string `json:"mbid"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Type   string `json:"type"`
	Year   *int   `json:"year"`
	Status string `json:"status"`
}

// Candidates is the answer of the manual search of a gap.
type Candidates struct {
	Query       string               `json:"query"`
	Current     *CurrentGroup        `json:"current"`
	Library     []LibrarySong        `json:"library"`
	MusicBrainz []CandidateRecording `json:"musicbrainz"`
}

type gapRow struct {
	status, group, rgTitle, rgArtist, rgType, rgDate string
	inserted                                         bool
	track                                            SourceTrack
}

// gapRowOf reads a row of an import of the person (library.ErrNotFound if it isn't theirs).
func (s *Service) gapRowOf(ctx context.Context, userID, importID int64, position int) (gapRow, error) {
	var g gapRow
	err := s.pool.QueryRow(ctx, `
		SELECT t.status, t.inserted, t.title, t.artists, t.album, t.isrc, t.duration_ms, t.explicit, t.external_id,
		       coalesce(t.release_group_mbid::text, ''), t.rg_title, t.rg_artist, t.rg_type, t.rg_date
		  FROM playlist_import_tracks t JOIN playlist_imports i ON i.id = t.import_id
		 WHERE i.id = $1 AND i.user_id = $2 AND t.position = $3`, importID, userID, position).Scan(
		&g.status, &g.inserted, &g.track.Title, &g.track.Artists, &g.track.Album, &g.track.ISRC, &g.track.DurationMs, &g.track.Explicit,
		&g.track.ExternalID, &g.group, &g.rgTitle, &g.rgArtist, &g.rgType, &g.rgDate)
	if errors.Is(err, pgx.ErrNoRows) {
		return g, library.ErrNotFound
	}
	return g, err
}

type groupState struct {
	status  string
	albumID int64
}

// groupStates tells which release groups are in the library, wanted or requested.
func (s *Service) groupStates(ctx context.Context, ids []string) (map[string]groupState, error) {
	out := map[string]groupState{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT release_group_mbid::text, min(id) FROM albums WHERE release_group_mbid = ANY($1::uuid[]) GROUP BY release_group_mbid`, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var al int64
		if err := rows.Scan(&id, &al); err != nil {
			rows.Close()
			return nil, err
		}
		out[id] = groupState{acquisition.StatusLibrary, al}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, q := range []struct{ sql, status string }{
		{`SELECT release_group_mbid::text FROM wanted_albums WHERE release_group_mbid = ANY($1::uuid[])`, acquisition.StatusWanted},
		{`SELECT release_group_mbid::text FROM requests WHERE kind = 'album' AND status = 'pending' AND release_group_mbid = ANY($1::uuid[])`, acquisition.StatusRequested},
	} {
		rows, err := s.pool.Query(ctx, q.sql, ids)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			if _, ok := out[id]; !ok {
				out[id] = groupState{status: q.status}
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func yearOf(date string) *int {
	if len(date) < 4 {
		return nil
	}
	y := 0
	for _, r := range date[:4] {
		if r < '0' || r > '9' {
			return nil
		}
		y = y*10 + int(r-'0')
	}
	return &y
}

// Candidates searches for what a row of the source list may be: songs of the
// library and MusicBrainz recordings with their albums. An empty query takes
// the first artist and the title of the row.
func (s *Service) Candidates(ctx context.Context, userID, importID int64, position int, q string) (Candidates, error) {
	row, err := s.gapRowOf(ctx, userID, importID, position)
	if err != nil {
		return Candidates{}, err
	}
	q = strings.Join(strings.Fields(q), " ")
	if q == "" {
		artist := ""
		if len(row.track.Artists) > 0 {
			artist = row.track.Artists[0]
		}
		q = strings.TrimSpace(artist + " " + cmp.Or(textnorm.CleanTitle(row.track.Title), row.track.Title))
	}
	if len([]rune(q)) > 200 {
		q = string([]rune(q)[:200])
	}
	res := Candidates{Query: q, Library: []LibrarySong{}, MusicBrainz: []CandidateRecording{}}

	// No kind: the broad search, so "artist title" (the prefilled query) still finds the song; only its tracks are used.
	found, err := library.New(s.pool).SearchPage(ctx, q, "", maxLibraryCandidates, 0, userID)
	if err != nil {
		return res, err
	}
	for _, t := range found.Tracks {
		res.Library = append(res.Library, LibrarySong{SongID: t.ID, Title: t.Title, Artist: t.Artist.Name, Album: t.Album.Name,
			AlbumID: t.Album.ID, DurationMs: t.DurationMS, HasCover: t.HasCover, CoverRev: t.CoverRev})
	}

	recs, err := s.searchRecordings(ctx, q)
	if err != nil {
		return res, err
	}
	ids := []string{}
	if row.group != "" {
		ids = append(ids, row.group)
	}
	for _, r := range recs {
		for _, g := range r.Groups {
			ids = append(ids, strings.ToLower(g.Album.MBID))
		}
	}
	valid := ids[:0]
	for _, id := range ids {
		if IsMBID(id) {
			valid = append(valid, id)
		}
	}
	states, err := s.groupStates(ctx, valid)
	if err != nil {
		return res, err
	}
	if row.group != "" {
		res.Current = &CurrentGroup{MBID: row.group, Title: row.rgTitle, Artist: row.rgArtist, Type: row.rgType, Year: yearOf(row.rgDate), Status: cmp.Or(states[row.group].status, acquisition.StatusNone)}
	}
	for _, r := range recs {
		cr := CandidateRecording{MBID: r.MBID, Title: r.Title, Artist: r.Artist, LengthMs: r.LengthMs, Groups: []CandidateGroup{}}
		for _, g := range r.Groups {
			id := strings.ToLower(g.Album.MBID)
			st := states[id]
			cg := CandidateGroup{MBID: id, Title: g.Album.Title, Artist: g.Album.Artist, ArtistMBID: g.Album.ArtistMBID, PrimaryType: g.Album.PrimaryType,
				SecondaryTypes: g.Album.SecondaryTypes, Year: g.Album.Year, Explicit: g.Explicit, Clean: g.Clean,
				Status: cmp.Or(st.status, acquisition.StatusNone), Current: id == row.group}
			if st.albumID != 0 {
				al := st.albumID
				cg.AlbumID = &al
			}
			cr.Groups = append(cr.Groups, cg)
		}
		res.MusicBrainz = append(res.MusicBrainz, cr)
	}
	return res, nil
}

// Choice is what the person picked for a row: a song of the library, or a
// recording together with one of the albums it appears on.
type Choice struct {
	SongID           int64
	RecordingMBID    string
	ReleaseGroupMBID string
}

// Choose assigns a row of the source list to a song of the library, or to a
// MusicBrainz recording and album. Rows that are in the playlist already
// can't be changed. The background job puts the song in place or loads the album.
func (s *Service) Choose(ctx context.Context, userID, importID int64, position int, c Choice) error {
	row, err := s.gapRowOf(ctx, userID, importID, position)
	if err != nil {
		return err
	}
	if row.status == StatusRemoved || (row.status == StatusMatched && row.inserted) {
		return ErrNotEditable
	}
	var o outcome
	if c.SongID != 0 {
		var mbid *string
		err := s.pool.QueryRow(ctx, `SELECT mbid::text FROM tracks WHERE id = $1`, c.SongID).Scan(&mbid)
		if errors.Is(err, pgx.ErrNoRows) {
			return library.ErrNotFound
		}
		if err != nil {
			return err
		}
		o = outcome{status: StatusMatched, songID: c.SongID}
		if mbid != nil {
			o.recording = *mbid
		}
	} else {
		rec, group := strings.ToLower(c.RecordingMBID), strings.ToLower(c.ReleaseGroupMBID)
		if !IsMBID(rec) || !IsMBID(group) {
			return library.ErrBadRequest
		}
		r, err := s.recordingByID(ctx, rec)
		if err != nil {
			return err
		}
		var g *acquisition.Album
		for i := range r.Groups {
			if strings.EqualFold(r.Groups[i].Album.MBID, group) {
				g = &r.Groups[i].Album
				break
			}
		}
		if g == nil {
			return ErrGroupMismatch
		}
		g.MBID = group
		if o, err = s.decideChoice(ctx, rec, r.Title, g, row.track); err != nil {
			return err
		}
	}
	var song *int64
	if o.songID != 0 {
		song = &o.songID
	}
	var rec, group, artistMBID *string
	var title, artist, typ, date string
	if o.recording != "" {
		rec = &o.recording
	}
	if g := o.group; g != nil {
		group, title, artist, typ, date, artistMBID = &g.MBID, g.Title, g.Artist, g.PrimaryType, g.FirstReleaseDate, g.ArtistMBID
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE playlist_import_tracks
		   SET status = $3, song_id = $4, recording_mbid = $5::uuid, release_group_mbid = $6::uuid, rg_title = $7, rg_artist = $8,
		       rg_artist_mbid = $9::uuid, rg_type = $10, rg_date = $11, inserted = false, attempts = 0
		 WHERE import_id = $1 AND position = $2 AND status <> 'removed' AND NOT (status = 'matched' AND inserted)`,
		importID, position, o.status, song, rec, group, title, artist, artistMBID, typ, date)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotEditable
	}
	s.Kick()
	return nil
}

// decideChoice does what resolveTrack does for the recording and album the person chose.
// The song on the album is looked for by the title of the source and by the title of the recording.
func (s *Service) decideChoice(ctx context.Context, rec, recTitle string, g *acquisition.Album, t SourceTrack) (outcome, error) {
	if id, err := s.songByRecording(ctx, []string{rec}, t.DurationMs); err != nil || id != 0 {
		return outcome{status: StatusMatched, songID: id, recording: rec, group: g}, err
	}
	for _, title := range []string{t.Title, recTitle} {
		t.Title = title
		if id, err := s.songInGroup(ctx, g.MBID, rec, t, keysOf(t)); err != nil || id != 0 {
			return outcome{status: StatusMatched, songID: id, recording: rec, group: g}, err
		}
	}
	if in, err := s.groupInLibrary(ctx, g.MBID); err != nil {
		return outcome{}, err
	} else if in {
		return outcome{status: StatusNotFound, recording: rec, group: g}, nil
	}
	return outcome{status: StatusMissing, recording: rec, group: g}, nil
}
