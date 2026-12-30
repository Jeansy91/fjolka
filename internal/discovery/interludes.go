package discovery

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jeansy91/fjolka/internal/textnorm"
)

// Intros, interludes, skits, outros and the like belong to their album and
// disturb elsewhere, so mixes, radios, playlist suggestions and theme
// playlists leave them out. Nothing tags them, so title and length have to
// tell.

const (
	// interludeNamed: a title that is nothing but "Intro" or "Skit #2" says
	// enough; only a long piece of that name is a song of its own.
	interludeNamed = 3 * time.Minute
	// interludeMarked: "Song (Intro)" may as well be a song, so it has to be
	// shorter.
	interludeMarked = 2 * time.Minute
	// Without such a word, only a track that is very short and at most a third
	// as long as is usual on its album counts. Albums of short songs (punk,
	// grindcore, children's songs) have a short median and keep theirs.
	interludeUnnamed = 75 * time.Second
	interludeOfAlbum = 3
	// interludeAlbumMin: on a shorter release there is nothing to compare with.
	interludeAlbumMin = 4
	// classicalTagWeight: how strong a genre of the artist has to be to make
	// its untagged tracks classical.
	classicalTagWeight = 0.5
)

func wordSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}

// The words are folded like textnorm.Words does it.
var (
	//nolint:misspell // "introduccion" is Spanish
	interludeMarkers = wordSet(`intro introduction introduccion introduzione einleitung
		interlude interludio zwischenspiel intermezzo intermission entracte segue outro skit skits
		prelude preludio vorspiel prologue prolog epilogue epilog overture postlude nachspiel`)
	// interludeFillers may stand next to a marker without making it a song.
	interludeFillers = wordSet(`the a an das die der ein eine el la le l pt part no nr teil
		i ii iii iv v vi vii viii ix x`)
	// classicalHints: in classical music a short "Prelude" is a work of its own.
	classicalHints = wordSet(`op opus bwv kv hwv rv woo major minor dur moll sonata sonate
		suite partita fugue fuge cantata kantate concerto symphony sinfonie`)
	classicalGenres = wordSet(`classical klassik klassische baroque barock opera oper orchestral
		kammermusik chamber`)
	// notClassical: "neo-classical metal" or "classic rock" are not classical.
	notClassical = wordSet(`metal rock pop crossover`)
)

// isClassicalGenre reports whether a genre is classical music.
func isClassicalGenre(genre string) bool {
	words := strings.Fields(textnorm.Words(genre))
	return slices.ContainsFunc(words, func(w string) bool { return classicalGenres[w] }) &&
		!slices.ContainsFunc(words, func(w string) bool { return notClassical[w] })
}

// isInterlude reports whether a track is an intro, interlude, skit or the
// like. albumMedianMS and albumTracks describe the tracks of known length on
// its album; a duration of 0 is unknown.
func isInterlude(title string, durationMS, albumMedianMS, albumTracks int, classical bool) bool {
	if classical {
		return false
	}
	// "Entr'acte" would fall apart into two words.
	words := strings.Fields(strings.ReplaceAll(textnorm.Words(title), " entr acte ", " entracte "))
	marker, plain := false, true
	for _, w := range words {
		switch {
		case classicalHints[w]:
			return false
		case interludeMarkers[w]:
			marker = true
		case !interludeFillers[w]:
			if _, err := strconv.Atoi(w); err != nil {
				plain = false
			}
		}
	}
	d := time.Duration(durationMS) * time.Millisecond
	switch {
	case marker && plain:
		if d <= interludeNamed {
			return true
		}
	case marker:
		if d > 0 && d <= interludeMarked {
			return true
		}
	}
	return albumTracks >= interludeAlbumMin && d > 0 && d <= interludeUnnamed &&
		durationMS*interludeOfAlbum <= albumMedianMS
}

// interludes returns which of the tracks are intros, interludes and the like.
// Only short tracks can be, and only the albums of very short ones are read
// for their median.
func (e *Engine) interludes(ctx context.Context, ids []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := e.pool.Query(ctx, `
		WITH c AS (
		  SELECT t.id, t.album_id, t.artist_id, t.title, t.duration_ms,
		         coalesce(nullif(t.genre, ''), nullif(al.genre, ''), '') AS genre
		    FROM tracks t JOIN albums al ON al.id = t.album_id
		   WHERE t.id = ANY($1) AND t.duration_ms <= $2),
		m AS (
		  SELECT a.album_id, s.n, s.median
		    FROM (SELECT DISTINCT album_id FROM c WHERE duration_ms BETWEEN 1 AND $3) a
		   CROSS JOIN LATERAL (
		     SELECT count(*) AS n, percentile_cont(0.5) WITHIN GROUP (ORDER BY o.duration_ms) AS median
		       FROM tracks o WHERE o.album_id = a.album_id AND o.duration_ms > 0) s)
		SELECT c.id, c.title, c.duration_ms, coalesce(m.median, 0)::int, coalesce(m.n, 0)::int, c.genre,
		       ARRAY(SELECT g.name FROM artist_genres g
		              WHERE c.genre = '' AND g.artist_id = c.artist_id AND g.weight >= $4)
		  FROM c LEFT JOIN m USING (album_id)`,
		ids, interludeNamed.Milliseconds(), interludeUnnamed.Milliseconds(), classicalTagWeight)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var title, genre string
		var duration, median, n int
		var artistGenres []string
		if err := rows.Scan(&id, &title, &duration, &median, &n, &genre, &artistGenres); err != nil {
			return nil, err
		}
		classical := isClassicalGenre(genre) || slices.ContainsFunc(artistGenres, isClassicalGenre)
		if isInterlude(title, duration, median, n, classical) {
			out[id] = true
		}
	}
	return out, rows.Err()
}

// dropInterludes removes intros, interludes and the like from the candidates
// of a mix, radio or suggestion. A liked one stays: a like is a clear wish.
func (e *Engine) dropInterludes(ctx context.Context, cands map[int64]*cand) error {
	var ids []int64
	for id, c := range cands {
		if !c.liked {
			ids = append(ids, id)
		}
	}
	skip, err := e.interludes(ctx, ids)
	for id := range skip {
		delete(cands, id)
	}
	return err
}

// dropThemeInterludes is dropInterludes for the two pools of a theme.
func (e *Engine) dropThemeInterludes(ctx context.Context, known, disc []*tcand) ([]*tcand, []*tcand, error) {
	var ids []int64
	for _, l := range [][]*tcand{known, disc} {
		for _, c := range l {
			if !c.liked {
				ids = append(ids, c.id)
			}
		}
	}
	skip, err := e.interludes(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	drop := func(c *tcand) bool { return skip[c.id] }
	return slices.DeleteFunc(known, drop), slices.DeleteFunc(disc, drop), nil
}
