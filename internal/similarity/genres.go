package similarity

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jeansy91/fjolka/internal/lastfm"
	"github.com/jeansy91/fjolka/internal/logsafe"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// Genre sources, as stored in artist_genres.
const (
	GenreSourceMusicBrainz = "musicbrainz"
	GenreSourceLastfm      = "lastfm"
)

const (
	// GenresRecheckAfter is how long the genres of an artist are kept before
	// the job asks again; genres hardly change.
	GenresRecheckAfter = 90 * 24 * time.Hour
	// maxGenresPerSource caps what is stored per artist and source.
	maxGenresPerSource = 15
	// minLastfmWeight drops Last.fm tags that few people used compared with
	// the top tag; the long tail is mostly noise.
	minLastfmWeight = 0.15
	maxGenreLen     = 60
)

// junkTags are Last.fm tags that say nothing about the music.
var junkTags = map[string]bool{
	"seen live": true, "favorites": true, "favourites": true, "favorite": true, "favourite": true, "all": true,
	"albums i own": true, "awesome": true, "love": true, "beautiful": true, "male vocalists": true,
	"female vocalists": true, "male vocalist": true, "female vocalist": true, "american": true, "british": true,
	"german": true, "english": true, "usa": true, "uk": true, "spotify": true, "my music": true, "good": true,
	"best": true, "cool": true, "amazing": true, "legend": true, "legends": true, "under 2000 listeners": true,
}

var decadeTag = regexp.MustCompile(`^\d{2,4}s$`)

// genreRow is one genre of an artist as stored.
type genreRow struct {
	name   string
	weight float64
}

// cleanGenre lower-cases a genre or tag name, trims it and collapses white
// space; "" for names that are unusable.
func cleanGenre(s string) string {
	s = strings.Join(strings.Fields(strings.ToLower(s)), " ")
	if s == "" || len(s) > maxGenreLen || strings.ContainsRune(s, 0) {
		return ""
	}
	return s
}

// weighGenres turns votes into weights relative to the top entry, merges
// names that clean to the same text (the best wins), and keeps the best limit.
func weighGenres(names []string, counts []int, limit int, minWeight float64, drop func(string) bool) []genreRow {
	top := 1
	for _, c := range counts {
		top = max(top, c)
	}
	best := map[string]float64{}
	for i, n := range names {
		name := cleanGenre(n)
		if name == "" || drop != nil && drop(name) {
			continue
		}
		w := min(1, float64(max(counts[i], 1))/float64(top))
		if w < minWeight {
			continue
		}
		best[name] = max(best[name], w)
	}
	out := make([]genreRow, 0, len(best))
	for n, w := range best {
		out = append(out, genreRow{n, w})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].weight != out[j].weight {
			return out[i].weight > out[j].weight
		}
		return out[i].name < out[j].name
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func isJunkTag(name string) bool { return junkTags[name] || decadeTag.MatchString(name) }

// dueGenreArtists lists the artists whose genres are to be looked up: never
// checked first, then the oldest.
func (s *Service) dueGenreArtists(ctx context.Context, lastfm bool) ([]artistRow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT ar.id, ar.name, coalesce(ar.mbid::text, '')
		  FROM artists ar
		 WHERE (ar.genres_checked_at IS NULL OR ar.genres_checked_at < now() - make_interval(secs => $1))
		   AND `+eligible(lastfm)+`
		 ORDER BY ar.genres_checked_at NULLS FIRST, ar.id`, GenresRecheckAfter.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []artistRow
	for rows.Next() {
		var a artistRow
		if err := rows.Scan(&a.id, &a.name, &a.mbid); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// runGenres looks up the genres of the due artists: MusicBrainz for artists
// with an ID, Last.fm top tags when a key is set. Like the similar-artist
// lookups it gives up after a few failures in a row.
func (s *Service) runGenres(ctx context.Context, lfKey string) error {
	if s.mb == nil && (lfKey == "" || s.lf == nil) {
		return nil
	}
	artists, err := s.dueGenreArtists(ctx, lfKey != "" && s.lf != nil)
	if err != nil {
		return err
	}
	if len(artists) == 0 {
		return nil
	}
	s.log.Info("artist genres lookup started", "artists", len(artists))
	fails := 0
	for _, a := range artists {
		s.setCurrent(a.name)
		err := s.processGenres(ctx, a, lfKey)
		if err == nil {
			fails = 0
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, lastfm.ErrBadKey) {
			return err
		}
		s.failed.Add(1)
		fails++
		s.log.Warn("artist genres lookup failed", "artist", logsafe.Clean(a.name), "err", logsafe.Err(err))
		if fails >= maxFailures {
			return fmt.Errorf("giving up after %d failed genre lookups in a row: %w", maxFailures, err)
		}
	}
	return nil
}

// processGenres asks the sources about one artist and stores the answers.
// Nothing is stored when a request fails, so the artist stays due. "Nothing
// known" is an answer: the old rows of that source go away.
func (s *Service) processGenres(ctx context.Context, a artistRow, lfKey string) error {
	bySource := map[string][]genreRow{}
	if s.mb != nil && a.mbid != "" {
		list, err := s.mb.ArtistGenres(ctx, a.mbid)
		if err != nil && !errors.Is(err, musicbrainz.ErrNotFound) {
			return err
		}
		names, counts := make([]string, len(list)), make([]int, len(list))
		for i, g := range list {
			names[i], counts[i] = g.Name, g.Count
		}
		bySource[GenreSourceMusicBrainz] = weighGenres(names, counts, maxGenresPerSource, 0, nil)
	}
	if lfKey != "" && s.lf != nil {
		list, err := s.lf.TopTags(ctx, lfKey, a.mbid, a.name)
		if err != nil {
			return err
		}
		names, counts := make([]string, len(list)), make([]int, len(list))
		for i, t := range list {
			names[i], counts[i] = t.Name, t.Count
		}
		bySource[GenreSourceLastfm] = weighGenres(names, counts, maxGenresPerSource, minLastfmWeight, isJunkTag)
	}
	if len(bySource) == 0 {
		return nil
	}
	return s.saveGenres(ctx, a.id, bySource)
}

// saveGenres replaces the rows of the given sources and marks the artist as
// checked, in one transaction.
func (s *Service) saveGenres(ctx context.Context, id int64, bySource map[string][]genreRow) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	for source, list := range bySource {
		if _, err := tx.Exec(ctx, `DELETE FROM artist_genres WHERE artist_id = $1 AND source = $2`, id, source); err != nil {
			return err
		}
		if len(list) == 0 {
			continue
		}
		names := make([]string, len(list))
		weights := make([]float32, len(list))
		for i, g := range list {
			names[i], weights[i] = g.name, float32(g.weight)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO artist_genres (artist_id, name, weight, source)
			SELECT $1, g.name, g.weight, $2 FROM unnest($3::text[], $4::float4[]) AS g(name, weight)`,
			id, source, names, weights); err != nil {
			return fmt.Errorf("store %s genres: %w", source, err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE artists SET genres_checked_at = now() WHERE id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
