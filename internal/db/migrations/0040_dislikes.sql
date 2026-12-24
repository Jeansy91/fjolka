-- Dislikes: the negative rating of a song, next to likes. A person likes or
-- dislikes a song, never both. Discovery never offers a disliked song again.
CREATE TABLE dislikes (
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    track_id   bigint NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, track_id)
);
CREATE INDEX dislikes_user_time_idx ON dislikes (user_id, created_at DESC, track_id DESC);
CREATE INDEX dislikes_track_idx ON dislikes (track_id);
