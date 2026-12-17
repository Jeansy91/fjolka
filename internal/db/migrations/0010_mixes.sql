-- Discovery range per person and the daily mixes.
--
-- users.discovery_range: how far from their taste a person wants radios and
-- mixes to go, 0 (favourites) to 4 (uncharted). Stored on the server so it
-- follows the person from device to device.
--
-- mixes: the generated mixes of one person, regenerated once a day or when
-- the range changes. kind is 'daily' (position 1..6, one per taste cluster)
-- or 'discovery' (never played artists only). artist_ids are the main
-- artists of the mix (most important first), album_ids up to four albums
-- for the cover collage, range_used the range the mix was made with.
--
-- mix_tracks: the tracks of a mix in order, each with its reason (the same
-- JSON as the reasons of a radio).
ALTER TABLE users
    ADD COLUMN discovery_range smallint NOT NULL DEFAULT 2 CHECK (discovery_range BETWEEN 0 AND 4);

CREATE TABLE mixes (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id     bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind        text NOT NULL CHECK (kind IN ('daily', 'discovery')),
    position    smallint NOT NULL,
    artist_ids  bigint[] NOT NULL DEFAULT '{}',
    genre       text,
    album_ids   bigint[] NOT NULL DEFAULT '{}',
    range_used  smallint NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX mixes_user_idx ON mixes (user_id, position);

CREATE TABLE mix_tracks (
    mix_id    bigint NOT NULL REFERENCES mixes (id) ON DELETE CASCADE,
    pos       smallint NOT NULL,
    track_id  bigint NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    reason    jsonb NOT NULL,
    PRIMARY KEY (mix_id, pos)
);
CREATE INDEX mix_tracks_track_idx ON mix_tracks (track_id);
