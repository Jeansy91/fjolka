-- The read-only key with which Home Assistant asks what a person's
-- Chromecast session plays and what comes next. It opens nothing else. One per
-- person; it is random enough to be stored as a plain SHA-256 and can't be
-- shown again.
CREATE TABLE home_assistant_keys (
    user_id      bigint      PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    secret_hash  bytea       NOT NULL UNIQUE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz
);
