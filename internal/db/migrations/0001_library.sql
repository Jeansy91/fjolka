-- Library core: artists, albums and tracks found by the scanner.
-- MusicBrainz IDs are stored when the tags carry them; matching against
-- MusicBrainz comes in a later milestone.

CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE artists (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name        text NOT NULL,
    -- Identity used by the scanner to merge tags into one artist.
    name_key    text NOT NULL UNIQUE,
    -- Lowercased sort name ("Beatles, The" style handled by the scanner).
    sort_key    text NOT NULL,
    -- Accent-folded, lowercased text for search.
    search_key  text NOT NULL,
    mbid        uuid,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX artists_sort_idx   ON artists (sort_key, id);
CREATE INDEX artists_search_idx ON artists USING gin (search_key gin_trgm_ops);

CREATE TABLE albums (
    id                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    title              text NOT NULL,
    artist_id          bigint NOT NULL REFERENCES artists (id),
    album_key          text NOT NULL UNIQUE,
    sort_key           text NOT NULL,
    search_key         text NOT NULL,
    year               int,
    genre              text,
    compilation        boolean NOT NULL DEFAULT false,
    mbid               uuid,
    release_group_mbid uuid,
    -- Filled after each scan from the album's tracks.
    track_count        int NOT NULL DEFAULT 0,
    duration_ms        bigint NOT NULL DEFAULT 0,
    cover_path         text,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX albums_artist_idx  ON albums (artist_id, year, id);
CREATE INDEX albums_sort_idx    ON albums (sort_key, id);
CREATE INDEX albums_recent_idx  ON albums (created_at DESC, id DESC);
CREATE INDEX albums_search_idx  ON albums USING gin (search_key gin_trgm_ops);

CREATE TABLE tracks (
    id                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    path               text NOT NULL UNIQUE,
    size               bigint NOT NULL,
    mtime_us           bigint NOT NULL,
    title              text NOT NULL,
    album_id           bigint NOT NULL REFERENCES albums (id),
    artist_id          bigint NOT NULL REFERENCES artists (id),
    disc_no            int,
    track_no           int,
    year               int,
    genre              text,
    duration_ms        int NOT NULL DEFAULT 0,
    format             text NOT NULL,
    codec              text,
    bitrate            int,
    sample_rate        int,
    bit_depth          int,
    channels           int,
    mbid               uuid,
    release_track_mbid uuid,
    -- Folder image next to the file, or the file itself if it has embedded art.
    cover_path         text,
    search_key         text NOT NULL,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX tracks_album_idx   ON tracks (album_id, disc_no, track_no, id);
CREATE INDEX tracks_artist_idx  ON tracks (artist_id);
CREATE INDEX tracks_search_idx  ON tracks USING gin (search_key gin_trgm_ops);
