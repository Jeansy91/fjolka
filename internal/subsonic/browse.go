package subsonic

import (
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
)

func (s *Server) registerBrowse() {
	s.register("getArtists", s.getArtists)
	s.register("getIndexes", s.getIndexes)
	s.register("getArtist", s.getArtist)
	s.register("getAlbum", s.getAlbum)
	s.register("getSong", s.getSong)
	s.register("getMusicDirectory", s.getMusicDirectory)
	s.register("getGenres", s.getGenres)
	s.register("getArtistInfo", s.getArtistInfo(false))
	s.register("getArtistInfo2", s.getArtistInfo(true))
	s.register("getAlbumInfo", s.getAlbumInfo)
	s.register("getAlbumInfo2", s.getAlbumInfo)
}

// folderOK reports whether the request may use the library: no
// musicFolderId, or the id of the one music folder.
func folderOK(c *call) bool {
	return !c.p.has("musicFolderId") || c.p.int("musicFolderId", -1) == musicFolderID
}

func (s *Server) getArtists(c *call) error {
	out := &ArtistsID3{IgnoredArticles: ignoredArticles}
	c.resp.Artists = out
	if !folderOK(c) {
		return nil
	}
	rows, err := s.allArtists(c.ctx(), c.user.ID)
	if err != nil {
		return err
	}
	names, groups := groupArtists(rows, artistRow.id3)
	for _, n := range names {
		out.Index = append(out.Index, IndexID3{Name: n, Artist: groups[n]})
	}
	return nil
}

func (s *Server) getIndexes(c *call) error {
	changed, err := s.libraryChanged(c.ctx())
	if err != nil {
		return err
	}
	out := &Indexes{LastModified: changed, IgnoredArticles: ignoredArticles}
	c.resp.Indexes = out
	// ifModifiedSince: nothing to send if the collection hasn't changed.
	if since := int64(c.p.int("ifModifiedSince", 0)); since > 0 && changed <= since || !folderOK(c) {
		return nil
	}
	rows, err := s.allArtists(c.ctx(), c.user.ID)
	if err != nil {
		return err
	}
	names, groups := groupArtists(rows, artistRow.folder)
	for _, n := range names {
		out.Index = append(out.Index, Index{Name: n, Artist: groups[n]})
	}
	return nil
}

func idParam(c *call, prefix string) (int64, error) {
	raw := c.p.str("id")
	if raw == "" {
		return 0, errMissing("id")
	}
	id, ok := parseKind(raw, prefix)
	if !ok {
		return 0, errNotFound("Entry")
	}
	return id, nil
}

func (s *Server) getArtist(c *call) error {
	id, err := idParam(c, prefixArtist)
	if err != nil {
		return err
	}
	a, err := s.artist(c.ctx(), c.user.ID, id)
	if err != nil {
		return err
	}
	ids, err := s.artistAlbumIDs(c.ctx(), a.ID)
	if err != nil {
		return err
	}
	albums, err := s.albumsByIDs(c.ctx(), c.user.ID, ids)
	if err != nil {
		return err
	}
	c.resp.Artist = &ArtistWithAlbums{ArtistID3: a.id3(), Album: albumList(albums)}
	return nil
}

func (s *Server) getAlbum(c *call) error {
	id, err := idParam(c, prefixAlbum)
	if err != nil {
		return err
	}
	a, err := s.album(c.ctx(), c.user.ID, id)
	if err != nil {
		return err
	}
	songs, err := s.albumSongs(c.ctx(), c.user.ID, id)
	if err != nil {
		return err
	}
	c.resp.Album = &AlbumWithSongs{AlbumID3: a.id3(), Song: songChildren(songs)}
	return nil
}

func (s *Server) getSong(c *call) error {
	id, err := idParam(c, prefixTrack)
	if err != nil {
		return err
	}
	song, err := s.song(c.ctx(), c.user.ID, id)
	if err != nil {
		return err
	}
	c.resp.Song = ptr(song.child())
	return nil
}

// rootDirectoryLimit caps the artists listed for the root folder; clients
// use getIndexes or getArtists for the full list.
const rootDirectoryLimit = 2000

// getMusicDirectory lists a folder: the music folder (artists), an artist
// (albums) or an album (songs).
func (s *Server) getMusicDirectory(c *call) error {
	raw := c.p.str("id")
	if raw == "" {
		return errMissing("id")
	}
	if raw == "1" || raw == "root" {
		rows, err := s.allArtists(c.ctx(), c.user.ID)
		if err != nil {
			return err
		}
		rows = rows[:min(len(rows), rootDirectoryLimit)]
		children := make([]Child, len(rows))
		for i, a := range rows {
			children[i] = a.dir()
		}
		c.resp.Directory = &Directory{ID: "1", Name: libraryName, Child: children}
		return nil
	}
	prefix, id, ok := parseID(raw)
	if !ok {
		return errNotFound("Directory")
	}
	switch prefix {
	case prefixArtist:
		a, err := s.artist(c.ctx(), c.user.ID, id)
		if err != nil {
			return err
		}
		ids, err := s.artistAlbumIDs(c.ctx(), a.ID)
		if err != nil {
			return err
		}
		albums, err := s.albumsByIDs(c.ctx(), c.user.ID, ids)
		if err != nil {
			return err
		}
		c.resp.Directory = &Directory{ID: artistID(a.ID), Parent: "1", Name: a.Name, Child: albumDirs(albums)}
	case prefixAlbum:
		a, err := s.album(c.ctx(), c.user.ID, id)
		if err != nil {
			return err
		}
		songs, err := s.albumSongs(c.ctx(), c.user.ID, id)
		if err != nil {
			return err
		}
		c.resp.Directory = &Directory{
			ID: albumID(a.ID), Parent: artistID(a.ArtistID), Name: a.Title, Starred: formatTimePtr(a.Starred),
			UserRating: a.Rating, PlayCount: a.PlayCount, Child: songChildren(songs),
		}
	default:
		return errNotFound("Directory")
	}
	return nil
}

// getGenres counts songs and albums per genre; spellings that differ only
// in case are one genre, shown in its most common spelling.
func (s *Server) getGenres(c *call) error {
	rows, err := s.db.Query(c.ctx(), `
		SELECT mode() WITHIN GROUP (ORDER BY genre COLLATE "C"), count(*), count(DISTINCT album_id)
		  FROM tracks WHERE genre IS NOT NULL AND genre <> ''
		 GROUP BY lower(genre) ORDER BY lower(genre)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := &Genres{}
	for rows.Next() {
		var g Genre
		if err := rows.Scan(&g.Value, &g.SongCount, &g.AlbumCount); err != nil {
			return err
		}
		out.Genre = append(out.Genre, g)
	}
	c.resp.Genres = out
	return rows.Err()
}

// preferGerman reports whether the client's language is German, which picks
// the German biography first.
func preferGerman(c *call) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.r.Header.Get("Accept-Language"))), "de")
}

// getArtistInfo and getArtistInfo2 differ only in the shape of similar
// artists. Biography and photo come from the artist information job; similar
// artists are the ones in this library (from the similarity graph).
func (s *Server) getArtistInfo(id3 bool) handler {
	return func(c *call) error {
		id, err := idParam(c, prefixArtist)
		if err != nil {
			return err
		}
		a, err := s.artist(c.ctx(), c.user.ID, id)
		if err != nil {
			return err
		}
		var bioDE, bioEN, nfoBio, imageURL *string
		err = s.db.QueryRow(c.ctx(), `SELECT bio_de, bio_en, nfo_bio, image_url FROM artist_info WHERE artist_id = $1`, a.ID).Scan(&bioDE, &bioEN, &nfoBio, &imageURL)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		bio := deref(bioEN)
		if bio == "" || (preferGerman(c) && deref(bioDE) != "") {
			bio = deref(bioDE)
		}
		if deref(nfoBio) != "" { // from the artist.nfo of the library
			bio = deref(nfoBio)
		}
		base := ArtistInfoBase{
			Biography: bio, MusicBrainzID: deref(a.MBID),
			SmallImageURL: deref(imageURL), MediumImageURL: deref(imageURL), LargeImageURL: deref(imageURL),
		}
		// Similar artists in the library come first (as the artist list shows
		// them); with includeNotPresent the others follow with a name only.
		var similar []artistRow
		var absent []string
		if n := clamp(c.p.int("count", 20), 0, 100); n > 0 {
			sims, err := s.lib.SimilarArtists(c.ctx(), a.ID, n)
			if err != nil {
				return err
			}
			var ids []int64
			for _, sa := range sims {
				switch {
				case sa.ID != nil:
					ids = append(ids, *sa.ID)
				case c.p.str("includeNotPresent") == "true":
					absent = append(absent, sa.Name)
				}
			}
			if similar, err = s.artistsByIDs(c.ctx(), c.user.ID, ids); err != nil {
				return err
			}
		}
		if id3 {
			out := &ArtistInfo2{ArtistInfoBase: base}
			for _, r := range similar {
				out.SimilarArtist = append(out.SimilarArtist, r.id3())
			}
			for _, name := range absent {
				out.SimilarArtist = append(out.SimilarArtist, ArtistID3{Name: name})
			}
			c.resp.ArtistInfo2 = out
		} else {
			out := &ArtistInfo{ArtistInfoBase: base}
			for _, r := range similar {
				out.SimilarArtist = append(out.SimilarArtist, r.folder())
			}
			for _, name := range absent {
				out.SimilarArtist = append(out.SimilarArtist, Artist{Name: name})
			}
			c.resp.ArtistInfo = out
		}
		return nil
	}
}

// getAlbumInfo and getAlbumInfo2 answer the same: there are no album notes,
// but the MusicBrainz release and the cover's source are known.
func (s *Server) getAlbumInfo(c *call) error {
	id, err := idParam(c, prefixAlbum)
	if err != nil {
		return err
	}
	var mbid, artURL *string
	err = s.db.QueryRow(c.ctx(), `SELECT mbid::text, art_url FROM albums WHERE id = $1`, id).Scan(&mbid, &artURL)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound("Album")
	}
	if err != nil {
		return err
	}
	c.resp.AlbumInfo = &AlbumInfo{
		MusicBrainzID: deref(mbid), SmallImageURL: deref(artURL), MediumImageURL: deref(artURL), LargeImageURL: deref(artURL),
	}
	return nil
}
