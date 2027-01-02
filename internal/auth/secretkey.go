package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// dbKeySetting is the settings row that holds the generated key when
// FJOLKA_SECRET_KEY is not set.
const dbKeySetting = "secret_key"

// ErrUnknownKey means a value was encrypted with a key this server doesn't have.
var ErrUnknownKey = errors.New("encrypted with an unknown key")

type secretKey struct {
	id   string
	raw  []byte
	aead cipher.AEAD
}

func newSecretKey(prefix string, raw []byte) (secretKey, error) {
	block, err := aes.NewCipher(raw)
	if err != nil {
		return secretKey{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return secretKey{}, err
	}
	fp := sha256.Sum256(append([]byte("fjolka key id\x00"), raw...))
	return secretKey{id: prefix + ":" + hex.EncodeToString(fp[:4]), raw: raw, aead: aead}, nil
}

// Keys encrypts secrets that must be read back later (app passwords, TOTP
// secrets). The
// current key encrypts; a previous key (the one stored in the database, after
// switching to FJOLKA_SECRET_KEY) is only used to decrypt old values.
type Keys struct {
	current secretKey
	others  []secretKey
	// dbKeyID is the id of the key in the settings table, if there is one
	// and it is not the current key.
	dbKeyID string
}

// ParseSecretKey decodes a base64 encoded 32-byte key.
func ParseSecretKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	var raw []byte
	var err error
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if raw, err = enc.DecodeString(s); err == nil {
			break
		}
	}
	if err != nil || len(raw) != 32 {
		return nil, errors.New("must be 32 random bytes, base64 encoded (for example from: openssl rand -base64 32)")
	}
	return raw, nil
}

// NewKeys makes keys from a base64 key, for tests and for LoadKeys.
func NewKeys(base64Key string) (*Keys, error) {
	raw, err := ParseSecretKey(base64Key)
	if err != nil {
		return nil, err
	}
	k, err := newSecretKey("env", raw)
	if err != nil {
		return nil, err
	}
	return &Keys{current: k}, nil
}

// LoadKeys returns the encryption keys. envKey is FJOLKA_SECRET_KEY; if it is
// empty a key is generated once and kept in the settings table (with a
// warning, because anyone with the database can then read it).
func LoadKeys(ctx context.Context, pool *pgxpool.Pool, envKey string, log *slog.Logger) (*Keys, error) {
	stored, err := readDBKey(ctx, pool)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(envKey) != "" {
		keys, err := NewKeys(envKey)
		if err != nil {
			return nil, fmt.Errorf("FJOLKA_SECRET_KEY: %w", err)
		}
		if stored != nil {
			old, err := newSecretKey("db", stored)
			if err != nil {
				return nil, err
			}
			keys.others = append(keys.others, old)
			keys.dbKeyID = old.id
		}
		return keys, nil
	}
	if stored == nil {
		fresh := make([]byte, 32)
		if _, err := rand.Read(fresh); err != nil {
			return nil, err
		}
		// A concurrent start may have stored a key first; read back the winner.
		if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING`,
			dbKeySetting, base64.StdEncoding.EncodeToString(fresh)); err != nil {
			return nil, err
		}
		if stored, err = readDBKey(ctx, pool); err != nil || stored == nil {
			return nil, fmt.Errorf("store secret key: %w", err)
		}
		log.Warn("FJOLKA_SECRET_KEY is not set: generated an encryption key for app passwords, two-factor secrets, download client and Prowlarr secrets and stored it in the database; " +
			"anyone who can read the database can decrypt app passwords, two-factor secrets and the stored download client and Prowlarr secrets; " +
			"setting FJOLKA_SECRET_KEY (openssl rand -base64 32) is recommended, existing secrets are migrated automatically")
	}
	k, err := newSecretKey("db", stored)
	if err != nil {
		return nil, err
	}
	return &Keys{current: k}, nil
}

func readDBKey(ctx context.Context, pool *pgxpool.Pool) ([]byte, error) {
	var v string
	err := pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1`, dbKeySetting).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := ParseSecretKey(v)
	if err != nil {
		return nil, fmt.Errorf("stored secret key is damaged: %w", err)
	}
	return raw, nil
}

// ID identifies the current key; it is stored next to every encrypted value.
func (k *Keys) ID() string { return k.current.id }

// Seal encrypts plain with the current key. The random nonce comes first.
func (k *Keys) Seal(plain []byte) ([]byte, error) {
	nonce := make([]byte, k.current.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return k.current.aead.Seal(nonce, nonce, plain, []byte(k.current.id)), nil
}

// Open decrypts a value that was sealed with the key named keyID.
func (k *Keys) Open(enc []byte, keyID string) ([]byte, error) {
	key, ok := k.find(keyID)
	if !ok {
		return nil, ErrUnknownKey
	}
	n := key.aead.NonceSize()
	if len(enc) < n {
		return nil, errors.New("encrypted value too short")
	}
	return key.aead.Open(nil, enc[:n], enc[n:], []byte(key.id))
}

func (k *Keys) find(id string) (secretKey, bool) {
	if k.current.id == id {
		return k.current, true
	}
	for _, o := range k.others {
		if o.id == id {
			return o, true
		}
	}
	return secretKey{}, false
}

// secretTables are the tables with a key_id column next to encrypted values.
var secretTables = []string{"subsonic_app_passwords", "prowlarr_config", "download_clients", "spotify_accounts", "user_two_factor", "music_assistant"}

// RemoveDBKeyIfUnused deletes the key kept in the settings table after
// FJOLKA_SECRET_KEY replaced it, but only when no encrypted value (app
// passwords, download clients, Prowlarr) still names it. Call it after every
// consumer has re-encrypted its values.
func (k *Keys) RemoveDBKeyIfUnused(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) error {
	if k.dbKeyID == "" {
		return nil
	}
	for _, t := range secretTables {
		var left int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM `+t+` WHERE key_id = $1`, k.dbKeyID).Scan(&left); err != nil {
			return err
		}
		if left > 0 {
			log.Warn("the encryption key stored in the database is still in use and was kept", "table", t, "count", left)
			return nil
		}
	}
	if _, err := pool.Exec(ctx, `DELETE FROM settings WHERE key = $1`, dbKeySetting); err != nil {
		return err
	}
	log.Info("removed the encryption key that was stored in the database; FJOLKA_SECRET_KEY is in use")
	return nil
}
