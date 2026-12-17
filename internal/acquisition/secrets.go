package acquisition

import (
	"context"
	"errors"
	"fmt"
)

// Sealer encrypts the secrets of download clients and Prowlarr (the same
// key as for app passwords, see auth.Keys).
type Sealer interface {
	ID() string
	Seal(plain []byte) ([]byte, error)
	Open(enc []byte, keyID string) ([]byte, error)
}

// ErrNoKey means no secret key is available, so secrets can't be stored.
var ErrNoKey = errors.New("no secret key to encrypt with")

// seal encrypts a secret; empty secrets are stored as NULL.
func (s *Service) seal(secret string) (enc []byte, keyID string, err error) {
	if secret == "" {
		return nil, "", nil
	}
	if s.keys == nil {
		return nil, "", ErrNoKey
	}
	enc, err = s.keys.Seal([]byte(secret))
	return enc, s.keys.ID(), err
}

// open decrypts a stored secret.
func (s *Service) open(enc []byte, keyID string) (string, error) {
	if len(enc) == 0 {
		return "", nil
	}
	if s.keys == nil {
		return "", ErrNoKey
	}
	b, err := s.keys.Open(enc, keyID)
	if err != nil {
		return "", fmt.Errorf("decrypt secret: %w", err)
	}
	return string(b), nil
}

// ReencryptSecrets encrypts stored secrets again with the current key,
// after FJOLKA_SECRET_KEY replaced the key kept in the database. Secrets
// sealed with a key this server doesn't have are left alone (and logged).
func (s *Service) ReencryptSecrets(ctx context.Context) error {
	if s.keys == nil {
		return nil
	}
	for _, t := range []struct{ table, col string }{{"prowlarr_config", "api_key_enc"}, {"download_clients", "secret_enc"}} {
		rows, err := s.pool.Query(ctx, fmt.Sprintf(`SELECT id::bigint, %s, key_id FROM %s WHERE %s IS NOT NULL AND key_id <> $1`, t.col, t.table, t.col), s.keys.ID())
		if err != nil {
			return err
		}
		type item struct {
			id    int64
			enc   []byte
			keyID string
		}
		var items []item
		for rows.Next() {
			var it item
			if err := rows.Scan(&it.id, &it.enc, &it.keyID); err != nil {
				rows.Close()
				return err
			}
			items = append(items, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, it := range items {
			plain, err := s.keys.Open(it.enc, it.keyID)
			if err != nil {
				s.log.Warn("cannot decrypt a stored secret, enter it again in the settings", "table", t.table, "err", err)
				continue
			}
			enc, err := s.keys.Seal(plain)
			if err != nil {
				return err
			}
			if _, err := s.pool.Exec(ctx, fmt.Sprintf(`UPDATE %s SET %s = $1, key_id = $2 WHERE id = $3 AND key_id = $4`, t.table, t.col),
				enc, s.keys.ID(), it.id, it.keyID); err != nil {
				return err
			}
		}
	}
	return nil
}
