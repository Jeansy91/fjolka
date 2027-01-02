-- Optional second factor and passkeys. The TOTP secret has to be read back to
-- check codes, so it is sealed with the server's secret key (see key_id);
-- enabled_at stays NULL until the person has confirmed a first code, and
-- last_step is the time step of the last accepted code, so that no code works
-- twice. Recovery codes are random enough to be stored as a plain SHA-256;
-- a used one is deleted.
CREATE TABLE user_two_factor (
    user_id    bigint      PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    secret_enc bytea       NOT NULL,
    key_id     text        NOT NULL,
    enabled_at timestamptz,
    last_step  bigint      NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE user_recovery_codes (
    user_id   bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash bytea  NOT NULL,
    PRIMARY KEY (user_id, code_hash)
);

-- A passkey only works at the exact address it was registered at: origin is
-- scheme://host[:port], rp_id its hostname.
-- credential is the WebAuthn credential record (public key, counter, flags).
CREATE TABLE user_passkeys (
    id            bigserial   PRIMARY KEY,
    user_id       bigint      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    credential_id bytea       NOT NULL UNIQUE,
    rp_id         text        NOT NULL,
    origin        text        NOT NULL,
    name          text        NOT NULL,
    credential    jsonb       NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_used_at  timestamptz
);

CREATE INDEX user_passkeys_user ON user_passkeys (user_id);
CREATE INDEX user_passkeys_origin ON user_passkeys (origin);

-- The WebAuthn user handle: random, so an authenticator never learns the id or
-- name behind it. Made at the first passkey registration.
ALTER TABLE users ADD COLUMN passkey_handle bytea UNIQUE;
