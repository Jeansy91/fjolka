package subsonic

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/lyrics"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

func (s *Server) registerLyrics() {
	s.register("getLyrics", s.getLyrics)
	s.register("getLyricsBySongId", s.getLyricsBySongID)
}

// songLyrics finds the lyrics of a song the way the web app does: an .lrc
// file, the tags, then LRCLIB if the server is set up for it. A song whose
// file isn't in the music folder has no lyrics (the web app answers 404 there).
func (s *Server) songLyrics(ctx context.Context, id int64) (library.TrackSummary, lyrics.Lyrics, error) {
	t, err := s.lib.TrackSummary(ctx, id)
	if errors.Is(err, library.ErrNotFound) {
		return t, lyrics.Lyrics{}, errNotFound("Song")
	}
	if err != nil || s.lyrics == nil || s.media == nil {
		return t, lyrics.Lyrics{}, err
	}
	path, ok := s.media.LibraryPath(t.Path)
	if !ok {
		return t, lyrics.Lyrics{}, nil
	}
	l, err := s.lyrics.Get(ctx, lyrics.Track{
		ID: id, Path: path, Title: t.Title, Artist: t.Artist, Album: t.Album, DurationMS: t.DurationMS,
	})
	return t, l, err
}

// plainText is the lyrics as unsynced text.
func plainText(l lyrics.Lyrics) string {
	if l.Lines != nil {
		return lyrics.Plain(l.Lines)
	}
	return l.Text
}

// getLyrics finds a song by artist and title (case is ignored, both must
// match as a whole) and answers with its lyrics as text.
func (s *Server) getLyrics(c *call) error {
	artist, title := strings.TrimSpace(c.p.str("artist")), strings.TrimSpace(c.p.str("title"))
	out := &LyricsText{Artist: artist, Title: title}
	c.resp.Lyrics = out
	words := textnorm.Tokens(artist + " " + title)
	if title == "" || len(words) == 0 {
		return nil
	}
	words = words[:min(len(words), 8)]
	patterns := make([]string, len(words))
	for i, w := range words {
		patterns[i] = "%" + escapeLike(w) + "%"
	}
	// The trigram index narrows the songs down, the exact check follows.
	var id int64
	err := s.db.QueryRow(c.ctx(), `
		SELECT t.id FROM tracks t JOIN artists ar ON ar.id = t.artist_id
		  JOIN artists cr ON cr.id = coalesce(t.credited_artist_id, t.artist_id)
		 WHERE t.search_key LIKE ALL ($1) AND lower(t.title) = lower($2)
		   AND ($3 = '' OR lower($3) IN (lower(ar.name), lower(cr.name)) OR $4 = ANY(string_to_array(ar.alt_keys, E'\n')))
		 ORDER BY t.id LIMIT 1`, patterns, title, artist, textnorm.Fold(artist)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, l, err := s.songLyrics(c.ctx(), id)
	if err != nil {
		return err
	}
	out.Value = plainText(l)
	return nil
}

// getLyricsBySongID (OpenSubsonic songLyrics) answers with the lyrics of a
// song, synced line by line if they have time stamps.
func (s *Server) getLyricsBySongID(c *call) error {
	id, err := idParam(c, prefixTrack)
	if err != nil {
		return err
	}
	t, l, err := s.songLyrics(c.ctx(), id)
	if err != nil {
		return err
	}
	out := &LyricsList{StructuredLyrics: []StructuredLyrics{}}
	c.resp.LyricsList = out
	if l.Instrumental || (l.Lines == nil && l.Text == "") {
		return nil
	}
	sl := StructuredLyrics{Lang: "xxx", DisplayArtist: t.Artist, DisplayTitle: t.Title, Line: []LyricLine{}}
	if l.Lines != nil {
		sl.Synced = true
		for _, ln := range l.Lines {
			sl.Line = append(sl.Line, LyricLine{Start: ptr(ln.Start), Value: ln.Text})
		}
	} else {
		for _, ln := range strings.Split(l.Text, "\n") {
			sl.Line = append(sl.Line, LyricLine{Value: strings.TrimRight(ln, "\r")})
		}
	}
	out.StructuredLyrics = []StructuredLyrics{sl}
	return nil
}
