-- Lyrics fetched from online sources. Local .lrc files and embedded tags
-- are read on demand and not stored. A row without text records that the
-- source had nothing, so it isn't asked again for a while.
CREATE TABLE lyrics (
    track_id     bigint PRIMARY KEY REFERENCES tracks (id) ON DELETE CASCADE,
    source       text NOT NULL,
    synced       text,
    plain        text,
    instrumental boolean NOT NULL DEFAULT false,
    fetched_at   timestamptz NOT NULL DEFAULT now()
);
