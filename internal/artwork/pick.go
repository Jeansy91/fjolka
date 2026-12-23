package artwork

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Pick returns the image file that is the cover of an album: the cover
// the artwork system has chosen (a downloaded one, a retouched one, a manual
// pick), or else the local one. An album that has not been looked at yet is
// handed to the automatic choice first (preference clean, fill or local),
// when the lookup fails or is switched off the local cover is what's left.
// The result is an image file, or an audio file with embedded art; "" means
// the album has no cover at all.
func (s *Service) Pick(ctx context.Context, albumID int64) (string, error) {
	var decided bool
	if err := s.pool.QueryRow(ctx, `SELECT art_checked_at IS NOT NULL OR art_manual FROM albums WHERE id = $1`, albumID).Scan(&decided); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			err = ErrNoAlbum
		}
		return "", err
	}
	if !decided {
		if err := s.Auto(ctx, albumID); err != nil {
			s.log.Warn("cover lookup for the import failed", "album", albumID, "err", err)
		}
	}
	return s.currentCover(ctx, albumID)
}

// currentCover is the stored cover, downloaded art first: it takes precedence
// over the local one everywhere in Fjolka.
func (s *Service) currentCover(ctx context.Context, albumID int64) (string, error) {
	var local, art string
	err := s.pool.QueryRow(ctx, `SELECT coalesce(cover_path, ''), coalesce(art_path, '') FROM albums WHERE id = $1`, albumID).Scan(&local, &art)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNoAlbum
	}
	if err != nil {
		return "", err
	}
	if f := s.File(art); f != "" && fileExists(f) {
		return f, nil
	}
	// Like the cover endpoint: a link out of the music folder doesn't count.
	if f, err := s.covers.Find("", local); err == nil {
		return f.Path, nil
	}
	return "", nil
}
