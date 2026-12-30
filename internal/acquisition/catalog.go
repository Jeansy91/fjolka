package acquisition

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

// Status of an album from the person's point of view.
const (
	StatusNone      = "none"
	StatusLibrary   = "library"
	StatusWanted    = "wanted"
	StatusRequested = "requested"
)

// LibraryAlbum is the library album that a release group is in.
type LibraryAlbum struct {
	ID       int64 `json:"id"`
	HasCover bool  `json:"hasCover"`
	CoverRev int   `json:"coverRev"`
}

// Album is a release group from MusicBrainz and what it means for the library.
type Album struct {
	MBID             string   `json:"mbid"`
	Title            string   `json:"title"`
	Artist           string   `json:"artist"`
	ArtistMBID       *string  `json:"artistMbid"`
	PrimaryType      string   `json:"primaryType"`
	SecondaryTypes   []string `json:"secondaryTypes"`
	FirstReleaseDate string   `json:"firstReleaseDate"`
	Year             *int     `json:"year"`
	// Status is none, library, wanted (approved, waiting for the download
	// pipeline) or requested (waiting for approval).
	Status  string        `json:"status"`
	Library *LibraryAlbum `json:"library,omitempty"`
	// ArtistLibraryID is the library artist with the album's artist MBID,
	// when there is one (set by markAlbums).
	ArtistLibraryID *int64 `json:"artistLibraryId,omitempty"`
	// Score is the search ranking, 0 to 100; only set in search results.
	Score int `json:"score,omitempty"`
	// DeezerID and CoverURL are only set in Deezer search results.
	DeezerID string `json:"deezerId,omitempty"`
	CoverURL string `json:"coverUrl,omitempty"`
}

// ArtistHit is an artist from a MusicBrainz search.
type ArtistHit struct {
	MBID           string `json:"mbid"`
	Name           string `json:"name"`
	Disambiguation string `json:"disambiguation"`
	Type           string `json:"type"`
	Score          int    `json:"score"`
	// LibraryID is set when the artist has albums in the library.
	LibraryID *int64 `json:"libraryId"`
	Monitored bool   `json:"monitored"`
	// Requested is true while a request to monitor the artist waits for approval.
	Requested bool `json:"requested"`
	// DeezerID and ImageURL are only set in Deezer search results.
	DeezerID string `json:"deezerId,omitempty"`
	ImageURL string `json:"imageUrl,omitempty"`
}

// SearchResult is the answer to a search.
type SearchResult struct {
	Artists []ArtistHit `json:"artists"`
	Albums  []Album     `json:"albums"`
	// Songs are recordings; only searched when SearchOptions.Songs is set.
	Songs []SongHit `json:"songs"`
}

// SearchOptions say what to search for.
type SearchOptions struct {
	// Limit is the number of hits per kind; 1 to 25.
	Limit int
	// Songs also searches recordings. It costs one more request.
	Songs bool
	// Kind limits the search to one kind (library.SearchArtists, SearchAlbums
	// or SearchTracks; empty means all): only that one request is made, and
	// albums and songs match by their title only. SearchTracks implies Songs.
	Kind string
	// Broad makes a search of one Kind match like the search without one.
	Broad bool
	// Source is SourceMusicBrainz (also when empty) or SourceDeezer.
	Source string
}

// Search sources.
const (
	SourceMusicBrainz = "musicbrainz"
	SourceDeezer      = "deezer"
)

// luceneSpecial are the characters that mean something in a Lucene query.
var luceneSpecial = strings.NewReplacer(
	`\`, `\\`, `+`, `\+`, `-`, `\-`, `!`, `\!`, `(`, `\(`, `)`, `\)`, `{`, `\{`, `}`, `\}`, `[`, `\[`, `]`, `\]`,
	`^`, `\^`, `"`, `\"`, `~`, `\~`, `*`, `\*`, `?`, `\?`, `:`, `\:`, `/`, `\/`, `&`, `\&`, `|`, `\|`,
)

// searchQuery builds a Lucene query where every word has to match one of
// the fields.
func searchQuery(text string, fields ...string) string {
	var parts []string
	for _, w := range strings.Fields(strings.ToValidUTF8(text, "")) {
		w = luceneSpecial.Replace(w)
		var alts []string
		for _, f := range fields {
			alts = append(alts, f+":"+w)
		}
		parts = append(parts, "("+strings.Join(alts, " OR ")+")")
	}
	return strings.Join(parts, " AND ")
}

// Search looks up artists and release groups (and, if asked, recordings) at
// MusicBrainz or Deezer and marks which are already in the library, wanted,
// requested or monitored. The kinds are searched at the same time; the
// MusicBrainz client spaces its requests.
func (s *Service) Search(ctx context.Context, q string, opt SearchOptions) (SearchResult, error) {
	res := SearchResult{Artists: []ArtistHit{}, Albums: []Album{}, Songs: []SongHit{}}
	q = strings.TrimSpace(q)
	if q == "" {
		return res, nil
	}
	if !s.online {
		return res, ErrOffline
	}
	limit := min(max(opt.Limit, 1), 25)
	artists := opt.Kind == "" || opt.Kind == library.SearchArtists
	albums := opt.Kind == "" || opt.Kind == library.SearchAlbums
	songs := (opt.Kind == "" && opt.Songs) || opt.Kind == library.SearchTracks
	// Without a kind, or when asked to, albums and songs match by artist too.
	broad := opt.Kind == "" || opt.Broad
	fields := func(title string) []string {
		if broad {
			return []string{title, "artist"}
		}
		return []string{title}
	}
	deezerSource := opt.Source == SourceDeezer
	if deezerSource && s.deezer == nil {
		return res, ErrDeezerOff
	}

	g, gctx := errgroup.WithContext(ctx)
	if artists {
		g.Go(func() (err error) {
			if deezerSource {
				res.Artists, err = s.deezerArtists(gctx, q, limit, broad)
			} else {
				res.Artists, err = s.searchArtists(gctx, q, limit)
			}
			return err
		})
	}
	if albums {
		g.Go(func() (err error) {
			if deezerSource {
				res.Albums, err = s.deezerAlbums(gctx, q, limit, broad)
			} else {
				res.Albums, err = s.searchAlbums(gctx, searchQuery(q, fields("releasegroup")...), limit)
			}
			return err
		})
	}
	if songs {
		g.Go(func() (err error) {
			if deezerSource {
				res.Songs, err = s.deezerSongs(gctx, q, limit, broad)
			} else {
				res.Songs, err = s.searchSongs(gctx, searchQuery(q, fields("recording")...), limit)
			}
			return err
		})
	}
	err := g.Wait()
	return res, err
}

// searchArtists looks up artists and marks which are in the library,
// monitored or requested.
func (s *Service) searchArtists(ctx context.Context, q string, limit int) ([]ArtistHit, error) {
	artists, err := s.fetchArtists(ctx, searchQuery(q, "artist", "alias", "sortname"), limit)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(artists))
	for _, a := range artists {
		ids = append(ids, strings.ToLower(a.ID))
	}
	inLib, monitored, requested, err := s.artistStates(ctx, ids)
	if err != nil {
		return nil, err
	}
	hits := make([]ArtistHit, 0, len(artists))
	for _, a := range artists {
		id := strings.ToLower(a.ID)
		h := ArtistHit{MBID: id, Name: a.Name, Disambiguation: a.Disambiguation, Type: a.Type, Score: a.Score,
			Monitored: monitored[id], Requested: requested[id]}
		if lib, ok := inLib[id]; ok {
			h.LibraryID = &lib
		}
		hits = append(hits, h)
	}
	return hits, nil
}

// fetchArtists is the artist search of MusicBrainz, from memory when it was
// asked lately. New answers are stored in the catalog.
func (s *Service) fetchArtists(ctx context.Context, query string, limit int) ([]musicbrainz.Artist, error) {
	key := cacheKey("mb-artist", query, limit)
	var artists []musicbrainz.Artist
	if s.found.get(key, s.now(), &artists) {
		return artists, nil
	}
	artists, err := s.mb.SearchArtists(ctx, query, limit)
	if err != nil {
		return nil, s.mbError(ctx, err)
	}
	if err := s.cacheArtists(ctx, artists); err != nil {
		return nil, err
	}
	s.found.put(key, s.now(), artists)
	return artists, nil
}

// fetchGroups is fetchArtists for release groups.
func (s *Service) fetchGroups(ctx context.Context, query string, limit int) ([]musicbrainz.ReleaseGroup, error) {
	key := cacheKey("mb-group", query, limit)
	var groups []musicbrainz.ReleaseGroup
	if s.found.get(key, s.now(), &groups) {
		return groups, nil
	}
	groups, err := s.mb.SearchReleaseGroups(ctx, query, limit)
	if err != nil {
		return nil, s.mbError(ctx, err)
	}
	if err := s.cacheGroups(ctx, groups); err != nil {
		return nil, err
	}
	s.found.put(key, s.now(), groups)
	return groups, nil
}

// searchAlbums looks up release groups for a Lucene query and marks their status.
func (s *Service) searchAlbums(ctx context.Context, query string, limit int) ([]Album, error) {
	groups, err := s.fetchGroups(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	albums := make([]Album, 0, len(groups))
	for _, g := range groups {
		albums = append(albums, albumFromGroup(g))
	}
	if err := s.markAlbums(ctx, albums, nil); err != nil {
		return nil, err
	}
	return albums, nil
}

// mbError turns a failed MusicBrainz call into one of the package's errors.
func (s *Service) mbError(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, musicbrainz.ErrNotFound):
		return ErrNotFound
	default:
		s.log.Warn("musicbrainz lookup failed", "err", err)
		return ErrUnavailable
	}
}

func albumFromGroup(g musicbrainz.ReleaseGroup) Album {
	a := Album{
		MBID: strings.ToLower(g.ID), Title: g.Title, Artist: musicbrainz.CreditName(g.ArtistCredit),
		PrimaryType: g.PrimaryType, SecondaryTypes: g.SecondaryTypes, FirstReleaseDate: g.FirstReleaseDate,
		Status: StatusNone, Score: g.Score,
	}
	if a.SecondaryTypes == nil {
		a.SecondaryTypes = []string{}
	}
	if y := g.Year(); y > 0 {
		a.Year = &y
	}
	if len(g.ArtistCredit) > 0 && g.ArtistCredit[0].Artist.ID != "" {
		id := strings.ToLower(g.ArtistCredit[0].Artist.ID)
		a.ArtistMBID = &id
	}
	return a
}

// mainFirst orders the library rows of one MusicBrainz ID, joined as ar: the
// artist that stands for the merged names, then one carrying one of its names,
// then any other ("X feat. Y").
const mainFirst = `ar.merged_into IS NOT NULL,
	EXISTS (SELECT 1 FROM artist_names n WHERE n.mbid = ar.mbid AND n.name_key = ar.name_key) DESC, ar.id`

// artistStates tells for MusicBrainz artist IDs which are in the library
// (with the library ID), monitored or requested.
func (s *Service) artistStates(ctx context.Context, ids []string) (inLib map[string]int64, monitored, requested map[string]bool, err error) {
	inLib, monitored, requested = map[string]int64{}, map[string]bool{}, map[string]bool{}
	if len(ids) == 0 {
		return
	}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (ar.mbid) ar.mbid::text, ar.id FROM artists ar
		 WHERE ar.mbid = ANY($1::uuid[]) AND EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ar.id)
		 ORDER BY ar.mbid, `+mainFirst, ids)
	if err != nil {
		return
	}
	for rows.Next() {
		var id string
		var lib int64
		if err = rows.Scan(&id, &lib); err != nil {
			rows.Close()
			return
		}
		inLib[id] = lib
	}
	if err = rows.Err(); err != nil {
		return
	}
	if monitored, err = s.idSet(ctx, `SELECT artist_mbid::text FROM monitored_artists WHERE artist_mbid = ANY($1::uuid[])`, ids); err != nil {
		return
	}
	requested, err = s.idSet(ctx, `SELECT artist_mbid::text FROM requests WHERE kind = 'artist' AND status = 'pending' AND artist_mbid = ANY($1::uuid[])`, ids)
	return
}

func (s *Service) idSet(ctx context.Context, query string, ids []string) (map[string]bool, error) {
	rows, err := s.pool.Query(ctx, query, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// libraryTitle is an album of the library artist without a release group ID.
type libraryTitle struct {
	key string
	LibraryAlbum
}

// markAlbums sets Status and Library of albums. Albums are in the library
// when an album has their release group ID. Where that is missing (the
// matcher didn't find it), titles of the library artist's albums count when
// they agree after folding case, accents and edition notes in brackets.
func (s *Service) markAlbums(ctx context.Context, albums []Album, byTitle []libraryTitle) error {
	if len(albums) == 0 {
		return nil
	}
	ids := make([]string, len(albums))
	for i, a := range albums {
		ids[i] = a.MBID
	}
	rows, err := s.pool.Query(ctx, `
		SELECT release_group_mbid::text, min(id), bool_or(cover_path IS NOT NULL OR art_path IS NOT NULL), max(art_rev)
		  FROM albums WHERE release_group_mbid = ANY($1::uuid[]) GROUP BY release_group_mbid`, ids)
	if err != nil {
		return err
	}
	lib := map[string]LibraryAlbum{}
	for rows.Next() {
		var id string
		var l LibraryAlbum
		if err := rows.Scan(&id, &l.ID, &l.HasCover, &l.CoverRev); err != nil {
			rows.Close()
			return err
		}
		lib[id] = l
	}
	if err := rows.Err(); err != nil {
		return err
	}
	states, err := AlbumStates(ctx, s.pool, ids)
	if err != nil {
		return err
	}
	artistIDs, err := s.libraryArtistIDs(ctx, albums)
	if err != nil {
		return err
	}
	titles := map[string]LibraryAlbum{}
	for _, t := range byTitle {
		titles[t.key] = t.LibraryAlbum
	}
	for i := range albums {
		a := &albums[i]
		if a.ArtistMBID != nil {
			if id, ok := artistIDs[strings.ToLower(*a.ArtistMBID)]; ok {
				a.ArtistLibraryID = &id
			}
		}
		if l, ok := lib[a.MBID]; ok {
			a.Status, a.Library = StatusLibrary, &l
		} else if l, ok := titles[titleKey(a.Title)]; ok && len(titles) > 0 {
			a.Status, a.Library = StatusLibrary, &l
		} else if st, ok := states[a.MBID]; ok {
			a.Status = st
		}
	}
	return nil
}

// libraryArtistIDs maps the artist MBIDs of albums (lowercase) to the IDs of
// library artists, in one query.
func (s *Service) libraryArtistIDs(ctx context.Context, albums []Album) (map[string]int64, error) {
	var mbids []string
	for _, a := range albums {
		if a.ArtistMBID != nil && *a.ArtistMBID != "" {
			mbids = append(mbids, *a.ArtistMBID)
		}
	}
	out := map[string]int64{}
	if len(mbids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT ON (ar.mbid) ar.mbid::text, ar.id FROM artists ar WHERE ar.mbid = ANY($1::uuid[])
		ORDER BY ar.mbid, `+mainFirst, mbids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m string
		var id int64
		if err := rows.Scan(&m, &id); err != nil {
			return nil, err
		}
		out[strings.ToLower(m)] = id
	}
	return out, rows.Err()
}

// titleKey folds a title for comparing: case, accents, spacing, and
// bracketed notes like "(Deluxe Edition)" don't matter.
func titleKey(t string) string {
	var b strings.Builder
	depth := 0
	for _, r := range t {
		switch r {
		case '(', '[':
			// A bracket after the first word is an edition note; at the
			// start it is part of the title.
			if depth > 0 || strings.TrimSpace(b.String()) != "" {
				depth++
				continue
			}
		case ')', ']':
			if depth > 0 {
				depth--
				continue
			}
		}
		if depth == 0 {
			b.WriteRune(r)
		}
	}
	return textnorm.Fold(b.String())
}

func (s *Service) cacheArtists(ctx context.Context, artists []musicbrainz.Artist) error {
	at := s.now()
	if len(artists) == 0 {
		return nil
	}
	// Same order everywhere, so concurrent upserts can't deadlock.
	artists = slices.Clone(artists)
	slices.SortStableFunc(artists, func(a, b musicbrainz.Artist) int {
		return strings.Compare(strings.ToLower(a.ID), strings.ToLower(b.ID))
	})
	b := &pgx.Batch{}
	for _, a := range artists {
		b.Queue(`
			INSERT INTO catalog_artists (mbid, name, sort_name, disambiguation, type, fetched_at) VALUES ($1::uuid, $2, $3, $4, $5, $6)
			ON CONFLICT (mbid) DO UPDATE SET name = excluded.name, sort_name = excluded.sort_name,
			       disambiguation = excluded.disambiguation, type = excluded.type, fetched_at = excluded.fetched_at`,
			strings.ToLower(a.ID), a.Name, a.SortName, a.Disambiguation, a.Type, at)
	}
	return s.pool.SendBatch(ctx, b).Close()
}

func (s *Service) cacheGroups(ctx context.Context, groups []musicbrainz.ReleaseGroup) error {
	at := s.now()
	if len(groups) == 0 {
		return nil
	}
	// Same order everywhere, so concurrent upserts can't deadlock.
	groups = slices.Clone(groups)
	slices.SortStableFunc(groups, func(a, b musicbrainz.ReleaseGroup) int {
		return strings.Compare(strings.ToLower(a.ID), strings.ToLower(b.ID))
	})
	b := &pgx.Batch{}
	for _, g := range groups {
		// Only a browse by artist carries ratings; a search must not erase them.
		var rating *float64
		votes := 0
		if g.Rating != nil && g.Rating.Value != nil {
			rating, votes = g.Rating.Value, g.Rating.Votes
		}
		b.Queue(`
			INSERT INTO catalog_release_groups (mbid, title, artist_mbids, artist_name, primary_type, secondary_types, first_release_date, fetched_at, rating, rating_votes)
			VALUES ($1::uuid, $2, $3::uuid[], $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (mbid) DO UPDATE SET title = excluded.title, artist_mbids = excluded.artist_mbids,
			       artist_name = excluded.artist_name, primary_type = excluded.primary_type,
			       secondary_types = excluded.secondary_types, first_release_date = excluded.first_release_date, fetched_at = excluded.fetched_at,
			       rating = coalesce(excluded.rating, catalog_release_groups.rating),
			       rating_votes = CASE WHEN excluded.rating IS NULL THEN catalog_release_groups.rating_votes ELSE excluded.rating_votes END`,
			strings.ToLower(g.ID), g.Title, creditIDs(g.ArtistCredit), musicbrainz.CreditName(g.ArtistCredit),
			g.PrimaryType, nonNil(g.SecondaryTypes), g.FirstReleaseDate, at, rating, votes)
	}
	return s.pool.SendBatch(ctx, b).Close()
}

func creditIDs(cs []musicbrainz.Credit) []string {
	ids := []string{}
	for _, c := range cs {
		if c.Artist.ID != "" {
			ids = append(ids, strings.ToLower(c.Artist.ID))
		}
	}
	return ids
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Artist is an artist page of the catalog.
type Artist struct {
	MBID           string `json:"mbid"`
	Name           string `json:"name"`
	Disambiguation string `json:"disambiguation"`
	Type           string `json:"type"`
	// LibraryID is set when the artist has albums in the library.
	LibraryID  *int64 `json:"libraryId"`
	Monitored  bool   `json:"monitored"`
	MonitorNew bool   `json:"monitorNew"`
	// MonitorPast is true when the older albums are wanted too.
	MonitorPast bool `json:"monitorPast"`
	// Requested is true while a request to monitor the artist waits for approval.
	Requested bool `json:"requested"`
}

// Groups are the release groups of an artist, newest first. Albums, EPs and
// singles are those without secondary types; live albums, compilations,
// soundtracks, remix albums and the rest are in Others.
type Groups struct {
	Albums  []Album `json:"albums"`
	EPs     []Album `json:"eps"`
	Singles []Album `json:"singles"`
	Others  []Album `json:"others"`
}

// Discography is an artist and their release groups.
type Discography struct {
	Artist Artist `json:"artist"`
	Groups Groups `json:"groups"`
	// FetchedAt is when MusicBrainz was asked; Stale is true when the cache
	// is older than DiscographyTTL because MusicBrainz couldn't be reached.
	FetchedAt time.Time `json:"fetchedAt"`
	Stale     bool      `json:"stale"`
	Online    bool      `json:"online"`
	// Owned counts the release groups left out because they are in the
	// library (only with MissingOnly).
	Owned int `json:"owned"`
}

// DiscographyOptions change what Discography returns.
type DiscographyOptions struct {
	// Refresh asks MusicBrainz even when the cache is fresh.
	Refresh bool
	// MissingOnly leaves out what is in the library.
	MissingOnly bool
}

// Discography returns the release groups of an artist, from the cache when it
// is younger than a week, else from MusicBrainz. When MusicBrainz can't be
// reached an older cache is still served (Stale). Unknown artists give
// ErrNotFound, and without a cache and with lookups off ErrOffline.
func (s *Service) Discography(ctx context.Context, mbid string, o DiscographyOptions) (Discography, error) {
	mbid, err := NormalizeID(mbid)
	if err != nil {
		return Discography{}, err
	}
	var d Discography
	var fetched *time.Time
	var cached bool
	err = s.pool.QueryRow(ctx, `SELECT discography_fetched_at FROM catalog_artists WHERE mbid = $1`, mbid).Scan(&fetched)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return d, err
	default:
		cached = fetched != nil
	}
	fresh := cached && s.now().Sub(*fetched) < DiscographyTTL && !o.Refresh
	if !fresh {
		switch err := s.refreshDiscography(ctx, mbid, o.Refresh); {
		case err == nil:
		case cached && !errors.Is(err, ErrNotFound) && ctx.Err() == nil:
			d.Stale = true // serve what we have
		default:
			return d, err
		}
	}
	d.Online = s.online
	return s.readDiscography(ctx, mbid, d, o)
}

// refreshDiscography browses the artist's release groups and stores them.
func (s *Service) refreshDiscography(ctx context.Context, mbid string, force bool) error {
	if !s.online {
		return ErrOffline
	}
	s.refresh.Lock()
	defer s.refresh.Unlock()
	if !force { // somebody else may have filled the cache while we waited
		var fetched *time.Time
		err := s.pool.QueryRow(ctx, `SELECT discography_fetched_at FROM catalog_artists WHERE mbid = $1`, mbid).Scan(&fetched)
		if err == nil && fetched != nil && s.now().Sub(*fetched) < DiscographyTTL {
			return nil
		}
	}
	start := s.now()
	a, err := s.mb.ArtistByID(ctx, mbid)
	if err != nil {
		return s.mbError(ctx, err)
	}
	groups, err := s.mb.ReleaseGroupsOfArtist(ctx, mbid)
	if err != nil {
		return s.mbError(ctx, err)
	}
	if err := s.cacheArtists(ctx, []musicbrainz.Artist{*a}); err != nil {
		return err
	}
	if err := s.cacheGroups(ctx, groups); err != nil {
		return err
	}
	// Groups MusicBrainz no longer lists for the artist (merged or deleted).
	if _, err := s.pool.Exec(ctx, `
		DELETE FROM catalog_release_groups WHERE artist_mbids = ARRAY[$1::uuid] AND fetched_at < $2`, mbid, start); err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE catalog_artists SET discography_fetched_at = $2 WHERE mbid = $1`, mbid, start)
	return err
}

func (s *Service) readDiscography(ctx context.Context, mbid string, d Discography, o DiscographyOptions) (Discography, error) {
	err := s.pool.QueryRow(ctx, `
		SELECT mbid::text, name, disambiguation, type, discography_fetched_at FROM catalog_artists WHERE mbid = $1`, mbid).
		Scan(&d.Artist.MBID, &d.Artist.Name, &d.Artist.Disambiguation, &d.Artist.Type, &d.FetchedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	inLib, monitored, requested, err := s.artistStates(ctx, []string{mbid})
	if err != nil {
		return d, err
	}
	if id, ok := inLib[mbid]; ok {
		d.Artist.LibraryID = &id
	}
	d.Artist.Monitored, d.Artist.Requested = monitored[mbid], requested[mbid]
	if d.Artist.Monitored {
		if err := s.pool.QueryRow(ctx, `SELECT monitor_new, monitor_past FROM monitored_artists WHERE artist_mbid = $1`, mbid).Scan(&d.Artist.MonitorNew, &d.Artist.MonitorPast); err != nil {
			return d, err
		}
	}

	rows, err := s.pool.Query(ctx, `
		SELECT mbid::text, title, artist_name, artist_mbids[1]::text, primary_type, secondary_types, first_release_date
		  FROM catalog_release_groups WHERE artist_mbids @> ARRAY[$1::uuid]`, mbid)
	if err != nil {
		return d, err
	}
	var albums []Album
	for rows.Next() {
		var a Album
		if err := rows.Scan(&a.MBID, &a.Title, &a.Artist, &a.ArtistMBID, &a.PrimaryType, &a.SecondaryTypes, &a.FirstReleaseDate); err != nil {
			rows.Close()
			return d, err
		}
		if len(a.FirstReleaseDate) >= 4 {
			if y, ok := atoi(a.FirstReleaseDate[:4]); ok {
				a.Year = &y
			}
		}
		a.Status = StatusNone
		albums = append(albums, a)
	}
	if err := rows.Err(); err != nil {
		return d, err
	}
	// Newest first; groups without a date last.
	sort.SliceStable(albums, func(i, j int) bool {
		a, b := albums[i], albums[j]
		if (a.FirstReleaseDate == "") != (b.FirstReleaseDate == "") {
			return a.FirstReleaseDate != ""
		}
		if a.FirstReleaseDate != b.FirstReleaseDate {
			return a.FirstReleaseDate > b.FirstReleaseDate
		}
		return a.Title < b.Title
	})

	titles, err := s.libraryTitles(ctx, mbid)
	if err != nil {
		return d, err
	}
	if err := s.markAlbums(ctx, albums, titles); err != nil {
		return d, err
	}
	d.Groups = Groups{Albums: []Album{}, EPs: []Album{}, Singles: []Album{}, Others: []Album{}}
	for _, a := range albums {
		if o.MissingOnly && a.Status == StatusLibrary {
			d.Owned++
			continue
		}
		switch {
		case len(a.SecondaryTypes) > 0:
			d.Groups.Others = append(d.Groups.Others, a)
		case a.PrimaryType == "Album":
			d.Groups.Albums = append(d.Groups.Albums, a)
		case a.PrimaryType == "EP":
			d.Groups.EPs = append(d.Groups.EPs, a)
		case a.PrimaryType == "Single":
			d.Groups.Singles = append(d.Groups.Singles, a)
		default:
			d.Groups.Others = append(d.Groups.Others, a)
		}
	}
	return d, nil
}

// libraryTitles are the albums of the library artist that have no release
// group ID, for matching by title.
func (s *Service) libraryTitles(ctx context.Context, artistMBID string) ([]libraryTitle, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT al.id, al.title, (al.cover_path IS NOT NULL OR al.art_path IS NOT NULL), al.art_rev
		  FROM albums al JOIN artists ar ON ar.id = al.artist_id
		 WHERE ar.mbid = $1 AND al.release_group_mbid IS NULL
		 ORDER BY al.id`, artistMBID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []libraryTitle
	for rows.Next() {
		var t libraryTitle
		var title string
		if err := rows.Scan(&t.ID, &title, &t.HasCover, &t.CoverRev); err != nil {
			return nil, err
		}
		t.key = titleKey(title)
		out = append(out, t)
	}
	return out, rows.Err()
}

func atoi(s string) (int, bool) {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}
	return n, true
}

// Missing returns the release groups of a library artist that aren't in the
// library. ErrNotFound for unknown artists, ErrNoMBID when the artist has no
// MusicBrainz ID (yet).
func (s *Service) Missing(ctx context.Context, libraryArtistID int64) (Discography, error) {
	var mbid *string
	err := s.pool.QueryRow(ctx, `SELECT mbid::text FROM artists WHERE id = $1`, libraryArtistID).Scan(&mbid)
	if errors.Is(err, pgx.ErrNoRows) {
		return Discography{}, ErrNotFound
	}
	if err != nil {
		return Discography{}, err
	}
	if mbid == nil {
		return Discography{}, ErrNoMBID
	}
	return s.Discography(ctx, *mbid, DiscographyOptions{MissingOnly: true})
}

// artistNameTTL is how long a cached artist name is trusted before MusicBrainz
// is asked again (artists are renamed rarely).
const artistNameTTL = 30 * 24 * time.Hour

// ArtistName returns the present name of an artist at MusicBrainz, from the
// catalog cache or, when it is missing or old and lookups are on, from
// MusicBrainz (which is cached). ok is false when the name is unknown, for
// example offline; a stale cached name is still returned then.
//
// With cachedOnly nothing is asked from MusicBrainz.
func (s *Service) ArtistName(ctx context.Context, mbid string, cachedOnly bool) (name string, ok bool) {
	mbid, err := NormalizeID(mbid)
	if err != nil {
		return "", false
	}
	var fetched time.Time
	err = s.pool.QueryRow(ctx, `SELECT name, fetched_at FROM catalog_artists WHERE mbid = $1`, mbid).Scan(&name, &fetched)
	have := err == nil && name != ""
	if have && (cachedOnly || !s.online || s.mb == nil || s.now().Sub(fetched) < artistNameTTL) {
		return name, true
	}
	if cachedOnly || !s.online || s.mb == nil {
		return "", false
	}
	a, lookupErr := s.mb.ArtistByID(ctx, mbid)
	if lookupErr != nil || a.Name == "" {
		return name, have
	}
	if err := s.cacheArtists(ctx, []musicbrainz.Artist{*a}); err != nil {
		s.log.Warn("could not cache an artist name", "err", err)
	}
	return a.Name, true
}

// OriginalDate returns the date a release group first came out ("1997",
// "1997-05" or "1997-05-21"), from the catalog cache or, when it is not there
// and lookups are on, from MusicBrainz (which is cached; a group without a
// date is asked again after artistNameTTL). ok is false when it is unknown.
//
// With cachedOnly nothing is asked from MusicBrainz.
func (s *Service) OriginalDate(ctx context.Context, mbid string, cachedOnly bool) (date string, ok bool) {
	mbid, err := NormalizeID(mbid)
	if err != nil {
		return "", false
	}
	var fetched time.Time
	err = s.pool.QueryRow(ctx, `SELECT first_release_date, fetched_at FROM catalog_release_groups WHERE mbid = $1`, mbid).Scan(&date, &fetched)
	if err == nil && date != "" {
		return date, true
	}
	if cachedOnly || !s.online || s.mb == nil || (err == nil && s.now().Sub(fetched) < artistNameTTL) {
		return "", false
	}
	g, lookupErr := s.mb.ReleaseGroupByID(ctx, mbid)
	if lookupErr != nil {
		return "", false
	}
	if err := s.cacheGroups(ctx, []musicbrainz.ReleaseGroup{*g}); err != nil {
		s.log.Warn("could not cache a release group", "err", err)
	}
	return g.FirstReleaseDate, g.FirstReleaseDate != ""
}
