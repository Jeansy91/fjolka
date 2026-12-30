package library

import (
	"context"
)

// TracksByIDs returns the tracks with the given IDs in that order, with the
// liked and disliked flags of the user. Unknown IDs are left out.
func (l *Library) TracksByIDs(ctx context.Context, userID int64, ids []int64) ([]Track, error) {
	out := make([]Track, 0, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := l.pool.Query(ctx, `
		SELECT `+trackCols("$1")+`
		  FROM unnest($2::bigint[]) WITH ORDINALITY AS want(id, pos)
		  JOIN tracks t ON t.id = want.id`+trackJoins+`
		 ORDER BY want.pos`, userID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t Track
		if err := scanTrack(rows, &t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ArtistsByIDs returns the artists with the given IDs in that order. Unknown
// IDs are left out, merged ones stand for their main artist.
func (l *Library) ArtistsByIDs(ctx context.Context, ids []int64) ([]Artist, error) {
	out := make([]Artist, 0, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	ids, err := l.MainArtists(ctx, ids)
	if err != nil {
		return nil, err
	}
	rows, err := l.pool.Query(ctx, `
		SELECT `+artistCols+`
		  FROM unnest($1::bigint[]) WITH ORDINALITY AS want(id, pos)
		  JOIN artists ar ON ar.id = want.id
		 ORDER BY want.pos`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a Artist
		if err := scanArtist(rows, &a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AlbumsByIDs returns the albums with the given IDs in that order. Unknown
// IDs are left out.
func (l *Library) AlbumsByIDs(ctx context.Context, ids []int64) ([]Album, error) {
	if len(ids) == 0 {
		return []Album{}, nil
	}
	rows, err := l.pool.Query(ctx, `
		SELECT `+albumCols+`
		  FROM unnest($1::bigint[]) WITH ORDINALITY AS want(id, pos)
		  JOIN albums al ON al.id = want.id
		  JOIN artists ar ON ar.id = al.artist_id
		 ORDER BY want.pos`, ids)
	if err != nil {
		return nil, err
	}
	return collectAlbums(rows)
}

// AlbumArtist returns the name of an album's artist.
func (l *Library) AlbumArtist(ctx context.Context, albumID int64) (string, error) {
	var name string
	err := l.pool.QueryRow(ctx, `SELECT ar.name FROM albums al JOIN artists ar ON ar.id = al.artist_id WHERE al.id = $1`, albumID).Scan(&name)
	return name, err
}
