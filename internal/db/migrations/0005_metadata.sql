-- MusicBrainz matching. mbid columns already exist (filled from tags by the
-- scanner); these columns record where an ID came from and how matching went.
--
--   mb_source      'tags' (read from the files), 'matched' (found by the
--                  matcher) or 'manual' (set by a person; never replaced)
--   mb_status      'pending'   still to do
--                  'matched'   done: an ID is known (albums: tracks mapped too)
--                  'unmatched' nothing confident found, retried after a while
--   mb_score       0..1 confidence of a matched ID
--   mb_checked_at  last time the matcher looked at the entity

ALTER TABLE artists
    ADD COLUMN mb_source     text CHECK (mb_source IN ('tags', 'matched', 'manual')),
    ADD COLUMN mb_status     text NOT NULL DEFAULT 'pending'
                             CHECK (mb_status IN ('pending', 'matched', 'unmatched')),
    ADD COLUMN mb_score      real,
    ADD COLUMN mb_checked_at timestamptz;

ALTER TABLE albums
    ADD COLUMN mb_source     text CHECK (mb_source IN ('tags', 'matched', 'manual')),
    ADD COLUMN mb_status     text NOT NULL DEFAULT 'pending'
                             CHECK (mb_status IN ('pending', 'matched', 'unmatched')),
    ADD COLUMN mb_score      real,
    ADD COLUMN mb_checked_at timestamptz;

-- One source for both track IDs (recording and release track).
ALTER TABLE tracks
    ADD COLUMN mb_source text CHECK (mb_source IN ('tags', 'matched', 'manual'));

-- IDs that came with the tags before this migration.
UPDATE artists SET mb_source = 'tags', mb_status = 'matched' WHERE mbid IS NOT NULL;
-- Albums with an ID still get one lookup for the release group and track IDs.
UPDATE albums  SET mb_source = 'tags' WHERE mbid IS NOT NULL;
UPDATE tracks  SET mb_source = 'tags' WHERE mbid IS NOT NULL OR release_track_mbid IS NOT NULL;

-- Work queues of the matcher, and lookups by ID later on.
CREATE INDEX artists_mbid_idx ON artists (mbid) WHERE mbid IS NOT NULL;
CREATE INDEX albums_mbid_idx  ON albums (mbid) WHERE mbid IS NOT NULL;
CREATE INDEX albums_release_group_idx ON albums (release_group_mbid) WHERE release_group_mbid IS NOT NULL;
CREATE INDEX tracks_mbid_idx  ON tracks (mbid) WHERE mbid IS NOT NULL;
CREATE INDEX artists_mb_todo_idx ON artists (id) WHERE mb_status <> 'matched';
CREATE INDEX albums_mb_todo_idx  ON albums (id) WHERE mb_status <> 'matched';
