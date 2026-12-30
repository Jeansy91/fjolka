package subsonic

import (
	"context"
	"strings"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

func (s *Server) registerSearch() {
	s.register("search3", s.search(3))
	s.register("search2", s.search(2))
	s.register("search", s.searchLegacy)
}

// searchTerms is a search query prepared for the database.
type searchTerms struct {
	// all is an empty query: everything matches, in id order. Apps such as
	// Symfonium and DSub page through the whole library this way.
	all bool
	// none is a query without any word characters ("!!!"): nothing matches.
	none     bool
	patterns []string // LIKE patterns, one per word, all must match search_key
	folded   string   // the words joined, for ranking exact and prefix matches
	prefix   string
}

// parseSearch folds a query like the web search does (case and accents are
// ignored, every word must match). Some apps send "" (two quote characters)
// or "*" to mean "everything".
func parseSearch(q string) searchTerms {
	if strings.Trim(q, " \t\"'*") == "" {
		return searchTerms{all: true}
	}
	tokens := textnorm.Tokens(q)
	if len(tokens) == 0 {
		return searchTerms{none: true}
	}
	tokens = tokens[:min(len(tokens), 8)]
	t := searchTerms{folded: strings.Join(tokens, " ")}
	for _, w := range tokens {
		t.patterns = append(t.patterns, "%"+escapeLike(w)+"%")
	}
	t.prefix = escapeLike(t.folded) + "%"
	return t
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// searchIDs returns one page of ids of artists (album artists), albums or
// songs. The empty query lists in id order, which an index serves directly
// (no sort, whatever the size of the library); a real query ranks exact
// matches, then prefix matches, then shorter names first, like the web search.
func (s *Server) searchIDs(ctx context.Context, kind string, t searchTerms, count, offset int) ([]int64, error) {
	if count <= 0 || t.none {
		return nil, nil
	}
	var table, alias, where, tie string
	switch kind {
	case prefixArtist:
		table, alias, tie = "artists", "x", "x.sort_key, x.id"
		where = `EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = x.id)`
	case prefixAlbum:
		table, alias, tie = "albums", "x", "x.sort_key, x.id"
	default:
		table, alias, tie = "tracks", "x", "x.id"
	}
	if t.all {
		if where != "" {
			where = " WHERE " + where
		}
		return s.ids(ctx, `SELECT x.id FROM `+table+` `+alias+where+` ORDER BY x.id LIMIT $1 OFFSET $2`, count, offset)
	}
	match := "x.search_key LIKE ALL ($1)"
	order := "(x.search_key = $2) DESC, (x.search_key LIKE $3) DESC, length(x.search_key)"
	if kind == prefixArtist {
		// Under any of their names, like the web search.
		match, order = library.ArtistSearch(alias, "$1", "$2", "$3")
	}
	if where != "" {
		where += " AND "
	}
	return s.ids(ctx, `
		SELECT x.id FROM `+table+` `+alias+`
		 WHERE `+where+match+`
		 ORDER BY `+order+`, `+tie+`
		 LIMIT $4 OFFSET $5`, t.patterns, t.folded, t.prefix, count, offset)
}

// searchPage reads the counts and offsets of search2 and search3.
type searchPage struct {
	artists, albums, songs       int
	artistOff, albumOff, songOff int
}

func readSearchPage(c *call) searchPage {
	n := func(name string) int { return clamp(c.p.int(name, 20), 0, maxListSize) }
	off := func(name string) int { return max(c.p.int(name, 0), 0) }
	return searchPage{
		artists: n("artistCount"), albums: n("albumCount"), songs: n("songCount"),
		artistOff: off("artistOffset"), albumOff: off("albumOffset"), songOff: off("songOffset"),
	}
}

type searchHits struct {
	artists []artistRow
	albums  []albumRow
	songs   []songRow
}

func (s *Server) runSearch(c *call, t searchTerms, pg searchPage) (searchHits, error) {
	var h searchHits
	if !folderOK(c) {
		return h, nil
	}
	ctx, uid := c.ctx(), c.user.ID
	ids, err := s.searchIDs(ctx, prefixArtist, t, pg.artists, pg.artistOff)
	if err != nil {
		return h, err
	}
	if h.artists, err = s.artistsByIDs(ctx, uid, ids); err != nil {
		return h, err
	}
	if ids, err = s.searchIDs(ctx, prefixAlbum, t, pg.albums, pg.albumOff); err != nil {
		return h, err
	}
	if h.albums, err = s.albumsByIDs(ctx, uid, ids); err != nil {
		return h, err
	}
	if ids, err = s.searchIDs(ctx, prefixTrack, t, pg.songs, pg.songOff); err != nil {
		return h, err
	}
	h.songs, err = s.songsByIDs(ctx, uid, ids)
	return h, err
}

// search answers search2 (folder style) and search3 (tag based); both find
// the same things.
func (s *Server) search(version int) handler {
	return func(c *call) error {
		if !c.p.has("query") {
			return errMissing("query")
		}
		h, err := s.runSearch(c, parseSearch(c.p.str("query")), readSearchPage(c))
		if err != nil {
			return err
		}
		if version == 3 {
			out := &SearchResult3{Album: albumList(h.albums), Song: songChildren(h.songs)}
			for _, a := range h.artists {
				out.Artist = append(out.Artist, a.id3())
			}
			c.resp.SearchResult3 = out
			return nil
		}
		out := &SearchResult2{Album: albumDirs(h.albums), Song: songChildren(h.songs)}
		for _, a := range h.artists {
			out.Artist = append(out.Artist, a.folder())
		}
		c.resp.SearchResult2 = out
		return nil
	}
}

// searchLegacy is the deprecated search of API 1.0: it finds songs by
// title, artist, album or any of them (every word has to match somewhere in
// the song, its artist or album). totalHits is only exact on the last page,
// counting the hits beyond the page would cost a full count.
func (s *Server) searchLegacy(c *call) error {
	query := strings.TrimSpace(strings.Join([]string{c.p.str("any"), c.p.str("title"), c.p.str("artist"), c.p.str("album")}, " "))
	count := clamp(c.p.int("count", 20), 0, maxListSize)
	offset := max(c.p.int("offset", 0), 0)
	out := &SearchResult{Offset: offset}
	c.resp.SearchResult = out
	if !folderOK(c) || count == 0 {
		out.TotalHits = offset
		return nil
	}
	ids, err := s.searchIDs(c.ctx(), prefixTrack, parseSearch(query), count+1, offset)
	if err != nil {
		return err
	}
	more := len(ids) > count
	ids = ids[:min(len(ids), count)]
	songs, err := s.songsByIDs(c.ctx(), c.user.ID, ids)
	if err != nil {
		return err
	}
	out.Match = songChildren(songs)
	out.TotalHits = offset + len(out.Match)
	if more {
		out.TotalHits++
	}
	return nil
}
