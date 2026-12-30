package subsonic

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/discovery"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

const (
	// defaultSimilarCount and maxSimilarCount bound getSimilarSongs and
	// getTopSongs (the Subsonic default is 50).
	defaultSimilarCount = 50
	maxSimilarCount     = 500
)

// Radio is the discovery engine as far as the Subsonic API needs it: the
// radio the web app uses, for the seeds that apps can ask about.
type Radio interface {
	Radio(ctx context.Context, userID int64, seed discovery.Seed, o discovery.Options) ([]discovery.Pick, error)
}

func (s *Server) registerSimilar() {
	s.register("getSimilarSongs", s.getSimilarSongs(false))
	s.register("getSimilarSongs2", s.getSimilarSongs(true))
	s.register("getTopSongs", s.getTopSongs)
}

// radioSeed turns the id of a song, album or artist into the seed of a radio.
// There is no album radio: an album starts the radio of its artist, or, for a
// compilation (whose "artist" is Various Artists), of its first song the
// person doesn't dislike.
func (s *Server) radioSeed(ctx context.Context, userID int64, raw string) (discovery.Seed, error) {
	prefix, id, ok := parseID(raw)
	if !ok {
		return discovery.Seed{}, errNotFound("Item")
	}
	switch prefix {
	case prefixTrack:
		var one int64
		if err := s.db.QueryRow(ctx, `SELECT id FROM tracks WHERE id = $1`, id).Scan(&one); err != nil {
			return discovery.Seed{}, notFoundOr(err, "Song")
		}
		return discovery.Seed{Kind: discovery.KindTrack, ID: id}, nil
	case prefixArtist:
		var one int64
		if err := s.db.QueryRow(ctx, `SELECT id FROM artists WHERE id = main_artist($1)`, id).Scan(&one); err != nil {
			return discovery.Seed{}, notFoundOr(err, "Artist")
		}
		return discovery.Seed{Kind: discovery.KindArtist, ID: one}, nil
	case prefixAlbum:
		var artist int64
		var compilation bool
		if err := s.db.QueryRow(ctx, `SELECT artist_id, compilation FROM albums WHERE id = $1`, id).Scan(&artist, &compilation); err != nil {
			return discovery.Seed{}, notFoundOr(err, "Album")
		}
		if compilation {
			var first int64
			err := s.db.QueryRow(ctx, `
				SELECT t.id FROM tracks t WHERE t.album_id = $1 AND `+library.NotDisliked("$2", "t.id")+`
				 ORDER BY t.disc_no NULLS FIRST, t.track_no NULLS LAST, t.id LIMIT 1`, id, userID).Scan(&first)
			if err == nil {
				return discovery.Seed{Kind: discovery.KindTrack, ID: first}, nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return discovery.Seed{}, err
			}
		}
		return discovery.Seed{Kind: discovery.KindArtist, ID: artist}, nil
	}
	return discovery.Seed{}, errNotFound("Item")
}

func notFoundOr(err error, what string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound(what)
	}
	return err
}

// getSimilarSongs and getSimilarSongs2 are the "radio" or "instant mix"
// button of apps: they run Fjolka's discovery radio for the song, album or
// artist, with the discovery range of the person asking. Like the web radio
// a song radio starts with the song itself. The engine makes at most 50
// songs per round, so longer lists take several rounds, each excluding what
// came before.
func (s *Server) getSimilarSongs(second bool) handler {
	return func(c *call) error {
		raw := c.p.str("id")
		if raw == "" {
			return errMissing("id")
		}
		count := clamp(c.p.int("count", defaultSimilarCount), 0, maxSimilarCount)
		out := &Songs{}
		if second {
			c.resp.SimilarSongs2 = out
		} else {
			c.resp.SimilarSongs = out
		}
		seed, err := s.radioSeed(c.ctx(), c.user.ID, raw)
		if err != nil {
			return err
		}
		if s.radio == nil || count == 0 {
			return nil
		}
		var ids, exclude []int64
		var after int64
		for len(ids) < count {
			picks, err := s.radio.Radio(c.ctx(), c.user.ID, seed, discovery.Options{
				Range: c.user.DiscoveryRange, Limit: min(count-len(ids), discovery.MaxLimit), Exclude: exclude, After: after,
			})
			if err != nil {
				return err
			}
			if len(picks) == 0 {
				break
			}
			for _, p := range picks {
				ids = append(ids, p.Track.ID)
				exclude = append(exclude, p.Track.ID)
			}
			after = picks[len(picks)-1].Track.ID
		}
		songs, err := s.songsByIDs(c.ctx(), c.user.ID, ids)
		if err != nil {
			return err
		}
		out.Song = songChildren(songs)
		return nil
	}
}

// getTopSongs lists the most played songs of an artist (by name): first by
// the person's own plays, then by everybody's plays, then by the
// ListenBrainz listens the similarity job stored, and finally in album
// order. Nothing is fetched from outside.
func (s *Server) getTopSongs(c *call) error {
	name := c.p.str("artist")
	if name == "" {
		return errMissing("artist")
	}
	count := clamp(c.p.int("count", defaultSimilarCount), 0, maxSimilarCount)
	out := &Songs{}
	c.resp.TopSongs = out
	if count == 0 {
		return nil
	}
	ids, err := s.ids(c.ctx(), `
		SELECT t.id
		  FROM tracks t
		  JOIN albums al ON al.id = t.album_id
		  LEFT JOIN (SELECT p.track_id, (count(*) FILTER (WHERE p.user_id = $1))::int AS own, count(*)::int AS total
		               FROM plays p
		              WHERE NOT p.skipped
		                AND p.track_id IN (SELECT t2.id FROM tracks t2 WHERE t2.artist_id IN (SELECT id FROM artists_by_key(ARRAY[$2::text])))
		              GROUP BY p.track_id) pc ON pc.track_id = t.id
		  LEFT JOIN track_popularity pop ON pop.track_id = t.id
		 WHERE t.artist_id IN (SELECT id FROM artists_by_key(ARRAY[$2::text]))
		 ORDER BY coalesce(pc.own, 0) DESC, coalesce(pc.total, 0) DESC, coalesce(pop.listens, 0) DESC,
		          al.year NULLS LAST, al.id, t.disc_no NULLS FIRST, t.track_no NULLS LAST, t.id
		 LIMIT $3`, c.user.ID, textnorm.Fold(name), count)
	if err != nil {
		return err
	}
	songs, err := s.songsByIDs(c.ctx(), c.user.ID, ids)
	if err != nil {
		return err
	}
	out.Song = songChildren(songs)
	return nil
}
