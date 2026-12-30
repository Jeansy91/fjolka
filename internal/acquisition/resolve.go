package acquisition

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// Resolved is the MusicBrainz entry of a hit of another source; one field is set.
type Resolved struct {
	Artist *ArtistHit `json:"artist,omitempty"`
	Album  *Album     `json:"album,omitempty"`
}

// resolveHits is how many search results Resolve looks through.
const resolveHits = 15

// Resolve finds the MusicBrainz artist (KindArtist) or release group
// (KindAlbum) of a name, or a name and title: in the library and the catalog,
// else with one search at MusicBrainz. The artist name (and the title) must
// agree after folding; otherwise it is ErrNotFound.
func (s *Service) Resolve(ctx context.Context, kind, artist, title string) (Resolved, error) {
	switch kind {
	case KindArtist:
		a, err := s.resolveName(ctx, artist)
		if err != nil {
			return Resolved{}, err
		}
		return Resolved{Artist: &a}, nil
	case KindAlbum:
		a, err := s.resolveTitle(ctx, artist, title)
		if err != nil {
			return Resolved{}, err
		}
		return Resolved{Album: &a}, nil
	}
	return Resolved{}, ErrBadKind
}

func (s *Service) resolveName(ctx context.Context, name string) (ArtistHit, error) {
	known, err := s.localArtists(ctx, []string{name})
	if err != nil {
		return ArtistHit{}, err
	}
	k := known[nameKey(name)]
	h := ArtistHit{MBID: k.libraryMBID, Name: name, Score: 100}
	if h.MBID == "" && len(k.mbids) == 1 {
		h.MBID = k.mbids[0]
	}
	if h.MBID != "" {
		err := s.pool.QueryRow(ctx, `SELECT name, disambiguation, type FROM catalog_artists WHERE mbid = $1`, h.MBID).
			Scan(&h.Name, &h.Disambiguation, &h.Type)
		if errors.Is(err, pgx.ErrNoRows) {
			err = s.pool.QueryRow(ctx, `SELECT ar.name FROM artists ar WHERE ar.mbid = $1 ORDER BY `+mainFirst+` LIMIT 1`, h.MBID).Scan(&h.Name)
		}
		if err != nil {
			return h, err
		}
	} else {
		if !s.online {
			return h, ErrOffline
		}
		quoted := musicbrainz.Quote(name)
		found, err := s.fetchArtists(ctx, "artist:"+quoted+" OR alias:"+quoted, resolveHits)
		if err != nil {
			return h, err
		}
		// Best ranked first; one of several of this name that is in the catalog
		// or library wins.
		best := -1
		for i, a := range found {
			if nameKey(a.Name) != nameKey(name) {
				continue
			}
			if slices.Contains(k.mbids, strings.ToLower(a.ID)) {
				best = i
				break
			}
			if best < 0 {
				best = i
			}
		}
		if best < 0 {
			return h, ErrNotFound
		}
		a := found[best]
		h = ArtistHit{MBID: strings.ToLower(a.ID), Name: a.Name, Disambiguation: a.Disambiguation, Type: a.Type, Score: a.Score}
	}
	inLib, monitored, requested, err := s.artistStates(ctx, []string{h.MBID})
	if err != nil {
		return h, err
	}
	h.Monitored, h.Requested = monitored[h.MBID], requested[h.MBID]
	if id, ok := inLib[h.MBID]; ok {
		h.LibraryID = &id
	} else if k.libraryID != 0 && k.libraryMBID == "" {
		h.LibraryID = &k.libraryID
	}
	return h, nil
}

func (s *Service) resolveTitle(ctx context.Context, artist, title string) (Album, error) {
	known, err := s.localArtists(ctx, []string{artist})
	if err != nil {
		return Album{}, err
	}
	ids := append([]string{}, known[nameKey(artist)].mbids...)
	want := albumMatch(artist, title)

	rows, err := s.pool.Query(ctx, `
		SELECT mbid::text, title, artist_name, artist_mbids[1]::text, primary_type, secondary_types, first_release_date
		  FROM catalog_release_groups WHERE artist_mbids && $1::uuid[]`, ids)
	if err != nil {
		return Album{}, err
	}
	defer rows.Close()
	var local []Album
	for rows.Next() {
		a := Album{Status: StatusNone}
		if err := rows.Scan(&a.MBID, &a.Title, &a.Artist, &a.ArtistMBID, &a.PrimaryType, &a.SecondaryTypes, &a.FirstReleaseDate); err != nil {
			return Album{}, err
		}
		if len(a.FirstReleaseDate) >= 4 {
			if y, ok := atoi(a.FirstReleaseDate[:4]); ok {
				a.Year = &y
			}
		}
		// The credit agrees, or its first artist is the one of that name.
		first := a.ArtistMBID != nil && slices.Contains(ids, *a.ArtistMBID)
		if titleKey(punctuation.Replace(a.Title)) == titleKey(punctuation.Replace(title)) && (first || albumMatch(a.Artist, a.Title) == want) {
			local = append(local, a)
		}
	}
	if err := rows.Err(); err != nil {
		return Album{}, err
	}

	if len(local) == 0 {
		if !s.online {
			return Album{}, ErrOffline
		}
		query := "releasegroup:" + musicbrainz.Quote(titleKey(title)) + " AND artist:" + musicbrainz.Quote(artist)
		groups, err := s.fetchGroups(ctx, query, resolveHits)
		if err != nil {
			return Album{}, err
		}
		for _, g := range groups {
			credited := nameKey(musicbrainz.CreditName(g.ArtistCredit)) == nameKey(artist) ||
				(len(g.ArtistCredit) > 0 && nameKey(g.ArtistCredit[0].Artist.Name) == nameKey(artist))
			if credited && titleKey(punctuation.Replace(g.Title)) == titleKey(punctuation.Replace(title)) {
				local = append(local, albumFromGroup(g))
			}
		}
		if len(local) == 0 {
			return Album{}, ErrNotFound
		}
	}

	// A plain album before singles, live albums and the like, then the earliest;
	// equals keep their order (the search ranking).
	rank := func(a Album) int {
		switch {
		case len(a.SecondaryTypes) > 0:
			return 2
		case a.PrimaryType == "Album":
			return 0
		}
		return 1
	}
	best := slices.MinFunc(local, func(a, b Album) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(cmp.Or(a.FirstReleaseDate, "9999"), cmp.Or(b.FirstReleaseDate, "9999")))
	})

	var titles []libraryTitle
	if best.ArtistMBID != nil {
		if titles, err = s.libraryTitles(ctx, *best.ArtistMBID); err != nil {
			return Album{}, err
		}
	}
	marked := []Album{best}
	if err := s.markAlbums(ctx, marked, titles); err != nil {
		return Album{}, err
	}
	return marked[0], nil
}
