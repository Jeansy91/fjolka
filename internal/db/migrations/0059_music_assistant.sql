-- The one Music Assistant whose players Fjolka can use. The token is sealed
-- with the server's secret key (see key_id). instance_id is Fjolka's source in
-- Music Assistant and app_password_id the app password that source signs in
-- with; it goes away when its owner changes the password.
CREATE TABLE music_assistant (
    id              int         PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    url             text        NOT NULL,
    token_enc       bytea       NOT NULL,
    key_id          text        NOT NULL,
    fjolka_url      text        NOT NULL,
    instance_id     text        NOT NULL,
    app_password_id bigint      REFERENCES subsonic_app_passwords(id) ON DELETE SET NULL,
    updated_at      timestamptz NOT NULL DEFAULT now()
);
