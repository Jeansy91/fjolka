-- Similarity graph: who sounds like whom, collected from ListenBrainz,
-- Last.fm and the listening history of the people on this server. Radios,
-- mixes and the "similar artists" row on artist pages are built on it.
--
-- artist_similarity: one row per artist, source and similar artist.
--   similar_key        the identity of the similar artist inside one source:
--                      its MusicBrainz ID as text, else its folded name
--                      (textnorm.Fold). Keeps rows for artists we don't own.
--   similar_mbid/name  as the source reported them
--   similar_artist_id  the matching artist of the library, found by MusicBrainz
--                      ID first, then by name; NULL for artists we don't own
--   source             'listenbrainz', 'lastfm', or 'local' (co-listening)
--   score              0..1, relative to the best neighbour of that artist
--                      in that source (the best one has 1)
--
-- track_similarity: both tracks are in the library. Sources are 'lastfm'
-- (track.getSimilar) and 'local' (played in the same listening session).
-- track_similarity_checked remembers which tracks were already asked about,
-- so Last.fm isn't queried again for 30 days.
--
-- track_popularity: how often a recording is played on ListenBrainz (top
-- recordings of its artist), matched by tracks.mbid. Tells familiar hits from
-- deep cuts later on.
--
-- artists.similarity_checked_at: when the job last fetched similar artists
-- for the artist; the partial index serves the work queue.
CREATE TABLE artist_similarity (
    artist_id         bigint NOT NULL REFERENCES artists (id) ON DELETE CASCADE,
    source            text NOT NULL CHECK (source IN ('listenbrainz', 'lastfm', 'local')),
    similar_key       text NOT NULL,
    similar_mbid      uuid,
    similar_name      text NOT NULL,
    similar_artist_id bigint REFERENCES artists (id) ON DELETE SET NULL,
    score             real NOT NULL CHECK (score >= 0 AND score <= 1),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (artist_id, source, similar_key)
);

CREATE INDEX artist_similarity_similar_idx ON artist_similarity (similar_artist_id) WHERE similar_artist_id IS NOT NULL;

CREATE TABLE track_similarity (
    track_id         bigint NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    similar_track_id bigint NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    source           text NOT NULL CHECK (source IN ('lastfm', 'local')),
    score            real NOT NULL CHECK (score >= 0 AND score <= 1),
    PRIMARY KEY (track_id, source, similar_track_id)
);

CREATE INDEX track_similarity_similar_idx ON track_similarity (similar_track_id);

CREATE TABLE track_similarity_checked (
    track_id   bigint PRIMARY KEY REFERENCES tracks (id) ON DELETE CASCADE,
    checked_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE track_popularity (
    track_id   bigint PRIMARY KEY REFERENCES tracks (id) ON DELETE CASCADE,
    listeners  int NOT NULL,
    listens    bigint NOT NULL,
    source     text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE artists ADD COLUMN similarity_checked_at timestamptz;

-- Work queue: artists never checked, and (by age) the ones due for a refresh.
CREATE INDEX artists_similarity_todo_idx ON artists (id) WHERE similarity_checked_at IS NULL;
CREATE INDEX artists_similarity_age_idx  ON artists (similarity_checked_at) WHERE similarity_checked_at IS NOT NULL;
