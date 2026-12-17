-- Per-user listening history and likes: the "you" signal for discovery.

CREATE TABLE plays (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id     bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- Kept when the file disappears; title/artist/album allow re-matching later.
    track_id    bigint REFERENCES tracks (id) ON DELETE SET NULL,
    title       text NOT NULL,
    artist      text NOT NULL,
    album       text NOT NULL,
    started_at  timestamptz NOT NULL,
    played_ms   int NOT NULL,
    duration_ms int NOT NULL,
    -- True when the listener moved on before the end (a negative signal).
    skipped     boolean NOT NULL,
    -- Where the play came from, e.g. "album:12", "search", "liked".
    context     text
);
CREATE INDEX plays_user_time_idx ON plays (user_id, started_at DESC);
CREATE INDEX plays_track_idx ON plays (track_id);

CREATE TABLE likes (
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    track_id   bigint NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, track_id)
);
CREATE INDEX likes_user_time_idx ON likes (user_id, created_at DESC, track_id DESC);
