package auth

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrInvalidHomeAssistantKey = errors.New("invalid key")
	ErrNoHomeAssistantKey      = errors.New("no Home Assistant key")
)

// homeAssistantPrefix makes the key recognisable, e.g. in a configuration file.
const homeAssistantPrefix = "fjha_"

// maxHomeAssistantKey is longer than any key; longer values aren't looked up.
const maxHomeAssistantKey = 64

// HomeAssistantKey is a person's key without its secret.
type HomeAssistantKey struct {
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

// HomeAssistantKeys manages the read-only key with which Home Assistant reads
// what a person's Chromecast session plays. Each person has at most one.
//
// There is deliberately no cache and no limiter: the secret has 100 random
// bits, so guessing is hopeless, and a Home Assistant with a revoked key polls
// forever, which would lock other apps behind the same address out of a shared
// limiter.
type HomeAssistantKeys struct {
	svc *Service
	log *slog.Logger
}

// NewHomeAssistantKeys creates the manager.
func NewHomeAssistantKeys(svc *Service, log *slog.Logger) *HomeAssistantKeys {
	return &HomeAssistantKeys{svc: svc, log: log}
}

// Status returns a person's key, nil when there is none.
func (h *HomeAssistantKeys) Status(ctx context.Context, userID int64) (*HomeAssistantKey, error) {
	var k HomeAssistantKey
	err := h.svc.pool.QueryRow(ctx, `SELECT created_at, last_used_at FROM home_assistant_keys WHERE user_id = $1`, userID).
		Scan(&k.CreatedAt, &k.LastUsedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &k, nil
}

// Create makes a new key and returns its secret, which can never be shown
// again. An earlier key of the person stops working at once.
func (h *HomeAssistantKeys) Create(ctx context.Context, userID int64) (HomeAssistantKey, string, error) {
	secret, err := newSecret()
	if err != nil {
		return HomeAssistantKey{}, "", err
	}
	secret = homeAssistantPrefix + secret
	var k HomeAssistantKey
	err = h.svc.pool.QueryRow(ctx, `
		INSERT INTO home_assistant_keys (user_id, secret_hash) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET secret_hash = EXCLUDED.secret_hash, created_at = now(), last_used_at = NULL
		RETURNING created_at, last_used_at`, userID, hashSecret(secret)).Scan(&k.CreatedAt, &k.LastUsedAt)
	if err != nil {
		return HomeAssistantKey{}, "", err
	}
	return k, secret, nil
}

// Revoke deletes a person's key.
func (h *HomeAssistantKeys) Revoke(ctx context.Context, userID int64) error {
	tag, err := h.svc.pool.Exec(ctx, `DELETE FROM home_assistant_keys WHERE user_id = $1`, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNoHomeAssistantKey
	}
	return nil
}

// Authenticate returns the person a key belongs to and notes that it was used.
func (h *HomeAssistantKeys) Authenticate(ctx context.Context, secret string) (User, error) {
	if secret == "" || len(secret) > maxHomeAssistantKey {
		return User{}, ErrInvalidHomeAssistantKey
	}
	var u User
	var lastUsed *time.Time
	err := h.svc.pool.QueryRow(ctx, `
		SELECT u.id, u.username, u.display_name, u.role, u.created_at, u.last_login_at, u.discovery_range, u.discovery_fetch, u.playlist_blend, u.avatar_rev, k.last_used_at
		  FROM home_assistant_keys k JOIN users u ON u.id = k.user_id
		 WHERE k.secret_hash = $1`, hashSecret(secret)).
		Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.CreatedAt, &u.LastLoginAt, &u.DiscoveryRange, &u.DiscoveryFetch, &u.PlaylistBlend, &u.AvatarRev, &lastUsed)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrInvalidHomeAssistantKey
	}
	if err != nil {
		return User{}, err
	}
	if lastUsed == nil || time.Since(*lastUsed) >= touchEvery {
		if _, err := h.svc.pool.Exec(ctx, `UPDATE home_assistant_keys SET last_used_at = now() WHERE user_id = $1`, u.ID); err != nil {
			h.log.Warn("update Home Assistant key usage", "err", err)
		}
	}
	return u, nil
}
