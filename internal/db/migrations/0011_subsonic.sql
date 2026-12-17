-- App passwords for the Subsonic API.
--
-- Subsonic clients authenticate with a token (md5 of password + salt), which
-- needs the password in plain text on the server. Account passwords are only
-- stored as hashes and are never accepted by the Subsonic API. Instead every
-- person creates one app password per client in the web app.
--
--   secret_enc    the secret, encrypted with AES-256-GCM (random nonce first),
--                 so the server can check tokens
--   key_id        which key encrypted secret_enc; rows with another key than
--                 the current one are re-encrypted on start
--   secret_hash   SHA-256 of the secret: finds an app password by API key and
--                 checks plain passwords without decrypting
--   last_used_at  updated at most every few minutes, not on every request
CREATE TABLE subsonic_app_passwords (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id      bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name         text NOT NULL,
    secret_enc   bytea NOT NULL,
    key_id       text NOT NULL,
    secret_hash  bytea NOT NULL UNIQUE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz
);
CREATE INDEX subsonic_app_passwords_user_idx ON subsonic_app_passwords (user_id);

-- Songs by genre and random songs of a genre (case-insensitive).
CREATE INDEX tracks_genre_idx ON tracks (lower(genre));
