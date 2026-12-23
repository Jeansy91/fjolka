package auth

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// SetAvatar checks and stores a person's profile picture (JPEG or PNG) and
// returns the updated account.
func (s *Service) SetAvatar(ctx context.Context, id int64, data []byte) (User, error) {
	img, err := encodeAvatar(data)
	if err != nil {
		return User{}, err
	}
	// The revision is the time in milliseconds, but always above the previous
	// one, even for uploads within the same millisecond.
	u, err := scanUser(s.pool.QueryRow(ctx, `
		UPDATE users
		   SET avatar = $2,
		       avatar_rev = greatest(floor(extract(epoch FROM clock_timestamp()) * 1000)::bigint, avatar_rev + 1)
		 WHERE id = $1
		RETURNING `+userCols, id, img))
	if err != nil {
		return User{}, err
	}
	s.invalidate()
	return u, nil
}

// RemoveAvatar deletes a person's profile picture, if there is one, and
// returns the updated account.
func (s *Service) RemoveAvatar(ctx context.Context, id int64) (User, error) {
	u, err := scanUser(s.pool.QueryRow(ctx, `
		UPDATE users SET avatar = NULL, avatar_rev = 0 WHERE id = $1
		RETURNING `+userCols, id))
	if err != nil {
		return User{}, err
	}
	s.invalidate()
	return u, nil
}

// Avatar returns a person's profile picture (JPEG) and its revision, or
// ErrAvatarMissing if there is no picture or no such person.
func (s *Service) Avatar(ctx context.Context, id int64) ([]byte, int64, error) {
	var img []byte
	var rev int64
	err := s.pool.QueryRow(ctx, `SELECT avatar, avatar_rev FROM users WHERE id = $1 AND avatar IS NOT NULL`, id).Scan(&img, &rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, ErrAvatarMissing
	}
	return img, rev, err
}
