package acquisition

import (
	"context"
	"strings"

	"github.com/jeansy91/fjolka/internal/deezer"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

// Deezer knows no MusicBrainz IDs. Its hits are matched to what is known here
// by folded artist name and title; Resolve finds the rest at MusicBrainz.

var punctuation = strings.NewReplacer("’", "'", "‘", "'", "`", "'", "´", "'", "‐", "-", "‑", "-", "–", "-")

// nameKey folds an artist name for comparing across sources.
func nameKey(name string) string { return textnorm.Fold(punctuation.Replace(name)) }

// albumMatch is the key of an album or song title by an artist across sources.
func albumMatch(artist, title string) string {
	return nameKey(artist) + "\x00" + titleKey(punctuation.Replace(title))
}

// nameForms are the spellings to look a folded or lower case name up with.
func nameForms(names []string) []string {
	var out []string
	for _, n := range names {
		for _, f := range []string{textnorm.Fold(n), strings.ToLower(n), nameKey(n)} {
			out = append(out, f, strings.ReplaceAll(f, "'", "’"))
		}
	}
	return out
}

// hasWords reports whether title contains every word of q.
func hasWords(title, q string) bool {
	title = nameKey(title)
	for _, w := range textnorm.Tokens(punctuation.Replace(q)) {
		if !strings.Contains(title, w) {
			return false
		}
	}
	return true
}

// askDeezer returns the hits of one kind, from memory when they were asked
// for lately. It asks for more than limit, as duplicates and hits that don't
// match are dropped afterwards.
func askDeezer[T any](ctx context.Context, s *Service, kind, q string, limit int,
	search func(context.Context, string, int) ([]T, error)) ([]T, error) {
	key := cacheKey("deezer-"+kind, q, limit)
	var hits []T
	if s.found.get(key, s.now(), &hits) {
		return hits, nil
	}
	hits, err := search(ctx, q, limit*2)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		s.log.Warn("deezer search failed", "err", err)
		return nil, ErrDeezerUnavailable
	}
	s.found.put(key, s.now(), hits)
	return hits, nil
}

// pickHits drops hits that don't match and keeps one of each key, the explicit
// one if there is one. The order of the first appearance is kept.
func pickHits[T any](hits []T, limit int, match func(T) bool, key func(T) string, explicit func(T) bool) []T {
	var out []T
	at := map[string]int{}
	for _, h := range hits {
		if !match(h) {
			continue
		}
		k := key(h)
		if i, ok := at[k]; !ok {
			at[k] = len(out)
			out = append(out, h)
		} else if explicit(h) && !explicit(out[i]) {
			out[i] = h
		}
	}
	return out[:min(len(out), limit)]
}

func (s *Service) deezerArtists(ctx context.Context, q string, limit int, broad bool) ([]ArtistHit, error) {
	found, err := askDeezer(ctx, s, "artist", q, limit, s.deezer.SearchArtists)
	if err != nil {
		return nil, err
	}
	hits := []ArtistHit{}
	var names []string
	for _, a := range found {
		if len(hits) < limit && (broad || hasWords(a.Name, q)) {
			hits = append(hits, ArtistHit{Name: a.Name, DeezerID: a.ID.String(), ImageURL: a.Picture})
			names = append(names, a.Name)
		}
	}
	known, err := s.localArtists(ctx, names)
	if err != nil {
		return nil, err
	}
	var ids []string
	for i := range hits {
		k := known[nameKey(hits[i].Name)]
		if len(k.mbids) == 1 {
			hits[i].MBID = k.mbids[0]
			ids = append(ids, hits[i].MBID)
		}
	}
	inLib, monitored, requested, err := s.artistStates(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range hits {
		h := &hits[i]
		h.Monitored, h.Requested = monitored[h.MBID], requested[h.MBID]
		if lib, ok := inLib[h.MBID]; ok {
			h.LibraryID = &lib
		} else if k := known[nameKey(h.Name)]; k.libraryID != 0 {
			h.LibraryID = &k.libraryID
		}
	}
	return hits, nil
}

// localArtist is what the database knows about an artist name.
type localArtist struct {
	// libraryID is the library artist of that name who has albums, or 0, and
	// libraryMBID their MusicBrainz ID, if known.
	libraryID   int64
	libraryMBID string
	// mbids are the MusicBrainz IDs known for the name, in library and catalog.
	mbids []string
}

// localArtists looks artist names up in the library and the catalog, keyed by nameKey.
func (s *Service) localArtists(ctx context.Context, names []string) (map[string]localArtist, error) {
	out := map[string]localArtist{}
	if len(names) == 0 {
		return out, nil
	}
	forms := nameForms(names)
	rows, err := s.pool.Query(ctx, `
		SELECT ar.name, coalesce(ar.mbid::text, ''), ar.id, EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ar.id)
		  FROM artists ar WHERE ar.name_key = ANY($1)
		UNION ALL
		SELECT name, mbid::text, 0, false FROM catalog_artists WHERE lower(name) = ANY($1)`, forms)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var name, mbid string
		var id int64
		var albums bool
		if err := rows.Scan(&name, &mbid, &id, &albums); err != nil {
			return nil, err
		}
		key := nameKey(name)
		a := out[key]
		if albums {
			a.libraryID, a.libraryMBID = id, mbid
		}
		if mbid != "" && !seen[key+mbid] {
			seen[key+mbid] = true
			a.mbids = append(a.mbids, mbid)
		}
		out[key] = a
	}
	return out, rows.Err()
}

func (s *Service) deezerAlbums(ctx context.Context, q string, limit int, broad bool) ([]Album, error) {
	found, err := askDeezer(ctx, s, "album", q, limit, s.deezer.SearchAlbums)
	if err != nil {
		return nil, err
	}
	found = pickHits(found, limit,
		func(a deezer.Album) bool { return broad || hasWords(a.Title, q) },
		// A single doesn't stand for the album of the same name.
		func(a deezer.Album) string { return albumMatch(a.Artist.Name, a.Title) + "\x00" + a.RecordType },
		func(a deezer.Album) bool { return a.Explicit })
	albums := make([]Album, 0, len(found))
	for _, a := range found {
		albums = append(albums, albumFromDeezer(a, a.Artist.Name))
	}
	return albums, s.markForeign(ctx, albums)
}

func albumFromDeezer(a deezer.Album, artist string) Album {
	out := Album{
		Title: a.Title, Artist: artist, DeezerID: a.ID.String(), CoverURL: a.Cover,
		SecondaryTypes: []string{}, Status: StatusNone,
	}
	switch a.RecordType {
	case "album":
		out.PrimaryType = "Album"
	case "ep":
		out.PrimaryType = "EP"
	case "single":
		out.PrimaryType = "Single"
	case "compile":
		out.PrimaryType, out.SecondaryTypes = "Album", []string{"Compilation"}
	}
	if len(a.ReleaseDate) >= 4 {
		if y, ok := atoi(a.ReleaseDate[:4]); ok && y > 0 {
			out.FirstReleaseDate, out.Year = a.ReleaseDate, &y
		}
	}
	return out
}

// knownGroup is a release group the database has a title for.
type knownGroup struct{ mbid, primaryType string }

// markForeign fills MBID, ArtistMBID, Status and Library of albums that come
// without MusicBrainz IDs, by artist name and title.
func (s *Service) markForeign(ctx context.Context, albums []Album) error {
	if len(albums) == 0 {
		return nil
	}
	names := make([]string, len(albums))
	for i, a := range albums {
		names[i] = a.Artist
	}
	artists, err := s.localArtists(ctx, names)
	if err != nil {
		return err
	}

	// Library albums of these artists.
	inLib := map[string]LibraryAlbum{}
	groups := map[string][]knownGroup{}
	rows, err := s.pool.Query(ctx, `
		SELECT ar.name, al.title, al.id, al.cover_path IS NOT NULL OR al.art_path IS NOT NULL, al.art_rev,
		       coalesce(al.release_group_mbid::text, '')
		  FROM albums al JOIN artists ar ON ar.id = al.artist_id
		 WHERE ar.name_key = ANY($1) ORDER BY al.id`, nameForms(names))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var artist, title, mbid string
		var l LibraryAlbum
		if err := rows.Scan(&artist, &title, &l.ID, &l.HasCover, &l.CoverRev, &mbid); err != nil {
			return err
		}
		key := albumMatch(artist, title)
		if _, ok := inLib[key]; !ok {
			inLib[key] = l
		}
		if mbid != "" {
			groups[key] = append(groups[key], knownGroup{mbid: mbid})
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	// Release groups of the catalog (by artist, which is indexed), and what is
	// wanted or asked for (small lists).
	ids := []string{}
	for _, a := range artists {
		ids = append(ids, a.mbids...)
	}
	rows, err = s.pool.Query(ctx, `
		SELECT artist_name, title, mbid::text, primary_type FROM catalog_release_groups WHERE artist_mbids && $1::uuid[]
		UNION ALL
		SELECT artist_name, title, release_group_mbid::text, primary_type FROM wanted_albums
		UNION ALL
		SELECT artist_name, title, release_group_mbid::text, '' FROM requests WHERE kind = 'album' AND status = 'pending'`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var artist, title string
		var g knownGroup
		if err := rows.Scan(&artist, &title, &g.mbid, &g.primaryType); err != nil {
			return err
		}
		key := albumMatch(artist, title)
		groups[key] = append(groups[key], g)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	// markAlbums needs IDs: mark those that have one, then go by title.
	var withID []Album
	var at []int
	for i := range albums {
		a := &albums[i]
		if k := artists[nameKey(a.Artist)]; len(k.mbids) == 1 {
			a.ArtistMBID = &k.mbids[0]
		}
		if id := onlyGroup(groups[albumMatch(a.Artist, a.Title)], a.PrimaryType); id != "" {
			a.MBID = id
			withID, at = append(withID, *a), append(at, i)
		}
	}
	if err := s.markAlbums(ctx, withID, nil); err != nil {
		return err
	}
	for i, a := range withID {
		albums[at[i]] = a
	}
	for i := range albums {
		a := &albums[i]
		if k := artists[nameKey(a.Artist)]; a.ArtistLibraryID == nil && k.libraryID != 0 {
			a.ArtistLibraryID = &k.libraryID
		}
		if l, ok := inLib[albumMatch(a.Artist, a.Title)]; ok && a.Status != StatusLibrary {
			a.Status, a.Library = StatusLibrary, &l
		}
	}
	return nil
}

// onlyGroup is the ID of the one release group meant, or "" when there is
// none or several. Among several those of the wanted type count.
func onlyGroup(groups []knownGroup, primaryType string) string {
	all, typed := map[string]bool{}, map[string]bool{}
	for _, g := range groups {
		all[g.mbid] = true
		if primaryType != "" && g.primaryType == primaryType {
			typed[g.mbid] = true
		}
	}
	for _, set := range []map[string]bool{all, typed} {
		if len(set) == 1 {
			for id := range set {
				return id
			}
		}
	}
	return ""
}

func (s *Service) deezerSongs(ctx context.Context, q string, limit int, broad bool) ([]SongHit, error) {
	found, err := askDeezer(ctx, s, "track", q, limit, s.deezer.SearchTracks)
	if err != nil {
		return nil, err
	}
	found = pickHits(found, limit,
		func(t deezer.Track) bool { return broad || hasWords(t.Title, q) },
		func(t deezer.Track) string { return albumMatch(t.Artist.Name, t.Title) },
		func(t deezer.Track) bool { return t.Explicit })

	songs := make([]SongHit, 0, len(found))
	var albums []Album
	var at []int
	var names []string
	for _, t := range found {
		songs = append(songs, SongHit{Title: t.Title, Artist: t.Artist.Name, LengthMs: t.Duration * 1000, DeezerID: t.ID.String()})
		names = append(names, t.Artist.Name)
		if t.Album.Title != "" {
			albums = append(albums, albumFromDeezer(t.Album, t.Artist.Name))
			at = append(at, len(songs)-1)
		}
	}
	if len(songs) == 0 {
		return songs, nil
	}
	if err := s.markForeign(ctx, albums); err != nil {
		return nil, err
	}
	for i := range albums {
		songs[at[i]].Album = &albums[i]
	}

	artists, err := s.localArtists(ctx, names)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT ar.name, t.title, t.id FROM tracks t JOIN artists ar ON ar.id = t.artist_id
		 WHERE ar.name_key = ANY($1) ORDER BY t.id`, nameForms(names))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	inLib := map[string]int64{}
	for rows.Next() {
		var artist, title string
		var id int64
		if err := rows.Scan(&artist, &title, &id); err != nil {
			return nil, err
		}
		if key := albumMatch(artist, title); inLib[key] == 0 {
			inLib[key] = id
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range songs {
		h := &songs[i]
		if k := artists[nameKey(h.Artist)]; len(k.mbids) == 1 {
			h.ArtistMBID = &k.mbids[0]
		}
		if id := inLib[albumMatch(h.Artist, h.Title)]; id != 0 {
			h.LibraryTrackID = &id
		}
	}
	return songs, nil
}
