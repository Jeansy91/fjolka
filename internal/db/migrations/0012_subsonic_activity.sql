-- Stars, ratings, playlists, play queue and bookmarks for the Subsonic API.
--
-- Track likes (table likes) are the stars of songs. Albums and artists get
-- their own like tables, so a Subsonic app can star them too; the web app
-- doesn't show them yet.
--
-- Ratings (1..5) are per person and kind; no row means "not rated".

CREATE TABLE album_likes (
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    album_id   bigint NOT NULL REFERENCES albums (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, album_id)
);
CREATE INDEX album_likes_user_time_idx ON album_likes (user_id, created_at DESC, album_id DESC);
-- Deleting an album looks its likes up by album.
CREATE INDEX album_likes_album_idx ON album_likes (album_id);

CREATE TABLE artist_likes (
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    artist_id  bigint NOT NULL REFERENCES artists (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, artist_id)
);
CREATE INDEX artist_likes_user_time_idx ON artist_likes (user_id, created_at DESC, artist_id DESC);
CREATE INDEX artist_likes_artist_idx ON artist_likes (artist_id);

CREATE TABLE track_ratings (
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    track_id   bigint NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    rating     smallint NOT NULL CHECK (rating BETWEEN 1 AND 5),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, track_id)
);
CREATE INDEX track_ratings_track_idx ON track_ratings (track_id);

CREATE TABLE album_ratings (
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    album_id   bigint NOT NULL REFERENCES albums (id) ON DELETE CASCADE,
    rating     smallint NOT NULL CHECK (rating BETWEEN 1 AND 5),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, album_id)
);
CREATE INDEX album_ratings_album_idx ON album_ratings (album_id);

CREATE TABLE artist_ratings (
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    artist_id  bigint NOT NULL REFERENCES artists (id) ON DELETE CASCADE,
    rating     smallint NOT NULL CHECK (rating BETWEEN 1 AND 5),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, artist_id)
);
CREATE INDEX artist_ratings_artist_idx ON artist_ratings (artist_id);

-- Playlists of a person. position is 0-based and may have gaps (a song that
-- disappears from the library leaves one); readers order by it and number
-- the entries themselves. A playlist is rewritten as a whole (delete and
-- insert from one array in one transaction), which is fast for thousands of
-- songs and keeps positions gap-free. Count and duration are computed when
-- read, so they stay right when songs disappear.
CREATE TABLE playlists (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       text NOT NULL,
    comment    text NOT NULL DEFAULT '',
    public     boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX playlists_user_idx ON playlists (user_id, id);
CREATE INDEX playlists_public_idx ON playlists (id) WHERE public;

CREATE TABLE playlist_tracks (
    playlist_id bigint NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
    position    int NOT NULL,
    track_id    bigint NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    PRIMARY KEY (playlist_id, position)
);
-- Deleting a song removes it from playlists.
CREATE INDEX playlist_tracks_track_idx ON playlist_tracks (track_id);

-- The play queue a Subsonic app saved, one per person (so another device can
-- carry on). The queue is a list of song ids, current_index points into it.
-- Entries are not foreign keys: a song that is gone is skipped when read.
CREATE TABLE play_queues (
    user_id       bigint PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    track_ids     bigint[] NOT NULL DEFAULT '{}',
    current_index int NOT NULL DEFAULT 0,
    position_ms   bigint NOT NULL DEFAULT 0,
    changed_at    timestamptz NOT NULL DEFAULT now(),
    changed_by    text NOT NULL DEFAULT ''
);

-- Resume points of long tracks (audiobooks, podcasts as files, DJ sets).
CREATE TABLE bookmarks (
    user_id     bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    track_id    bigint NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    position_ms bigint NOT NULL,
    comment     text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    changed_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, track_id)
);
CREATE INDEX bookmarks_track_idx ON bookmarks (track_id);
