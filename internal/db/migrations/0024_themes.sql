-- Theme playlists and artist genres.
--
-- artist_genres: genres and tags of an artist from MusicBrainz and Last.fm,
-- filled by the similarity job. name is lower case and trimmed, weight is
-- relative to the artist's top tag (0..1). Theme matching counts them next
-- to the genre tags of the files.
--
-- theme_playlists: dynamic playlists of one person. kind 'custom' is a theme
-- the person named themselves, 'genre' one of the ready-made "for you"
-- playlists that Fjolka picks from the genres of the library. query is what
-- was typed (or the genre), theme_key the entry of the built-in theme
-- catalogue it was resolved to, terms the genres it matched (for display),
-- album_ids up to four albums for the cover collage, range_used the
-- discovery range it was made with, position the order of the ready-made
-- ones. refreshed_at is when the tracks were chosen; they are chosen anew
-- once a day, on request, and when the range changes.
--
-- theme_tracks: the tracks of a theme playlist in order, each with its reason
-- (the same JSON as the reasons of a radio).
--
-- The expression indexes on tracks and albums serve the genre matching.
CREATE TABLE artist_genres (
    artist_id bigint NOT NULL REFERENCES artists (id) ON DELETE CASCADE,
    name      text NOT NULL,
    weight    real NOT NULL CHECK (weight >= 0 AND weight <= 1),
    source    text NOT NULL CHECK (source IN ('musicbrainz', 'lastfm')),
    PRIMARY KEY (artist_id, source, name)
);
CREATE INDEX artist_genres_name_idx ON artist_genres (name);

ALTER TABLE artists ADD COLUMN genres_checked_at timestamptz;

CREATE INDEX tracks_genre_lower_idx ON tracks (lower(genre)) WHERE genre IS NOT NULL;
CREATE INDEX albums_genre_lower_idx ON albums (lower(genre)) WHERE genre IS NOT NULL;

CREATE TABLE theme_playlists (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id      bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('custom', 'genre')),
    name         text NOT NULL,
    query        text NOT NULL,
    theme_key    text,
    terms        text[] NOT NULL DEFAULT '{}',
    album_ids    bigint[] NOT NULL DEFAULT '{}',
    range_used   smallint NOT NULL DEFAULT 2,
    position     smallint NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL DEFAULT now(),
    refreshed_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX theme_playlists_user_idx ON theme_playlists (user_id, kind, position, id);

CREATE TABLE theme_tracks (
    theme_id bigint NOT NULL REFERENCES theme_playlists (id) ON DELETE CASCADE,
    pos      smallint NOT NULL,
    track_id bigint NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    reason   jsonb NOT NULL,
    PRIMARY KEY (theme_id, pos)
);
CREATE INDEX theme_tracks_track_idx ON theme_tracks (track_id);
