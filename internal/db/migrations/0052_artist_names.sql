-- A band that changed its name keeps its MusicBrainz ID, but the tags of old
-- albums carry the old name, so the library has one artists row per name. The
-- names MusicBrainz knows tell which rows are one artist; package artistnames
-- merges them and says how.

-- artist_names: the names of a MusicBrainz artist. name_key is the folded
-- name (textnorm.Fold, like artists.name_key). One is 'current', 'former'
-- ones are names it no longer goes by, 'alias' is any other spelling.
CREATE TABLE artist_names (
    mbid     uuid NOT NULL,
    name     text NOT NULL,
    name_key text NOT NULL,
    kind     text NOT NULL CHECK (kind IN ('current', 'former', 'alias')),
    PRIMARY KEY (mbid, name_key)
);

-- Which IDs have been looked up, also those without any names.
CREATE TABLE artist_names_checked (
    mbid       uuid PRIMARY KEY,
    checked_at timestamptz NOT NULL DEFAULT now()
);

-- merged_into is the row that stands for the artist when this one is another
-- of their names; merges never chain. alt_keys are the other folded names the
-- artist is found by, joined with newlines. Both may be NULL, also because
-- undo snapshots of older versions don't have them.
ALTER TABLE artists
    ADD COLUMN merged_into bigint REFERENCES artists (id) ON DELETE SET NULL,
    ADD COLUMN alt_keys    text;
CREATE INDEX artists_merged_idx ON artists (merged_into) WHERE merged_into IS NOT NULL;
CREATE INDEX artists_alt_idx ON artists USING gin (alt_keys gin_trgm_ops);

-- artist_id of tracks and albums is always the main artist; credited_artist_id
-- is the row of the name in the tags when that is another one.
ALTER TABLE tracks ADD COLUMN credited_artist_id bigint REFERENCES artists (id) ON DELETE SET NULL;
ALTER TABLE albums ADD COLUMN credited_artist_id bigint REFERENCES artists (id) ON DELETE SET NULL;
CREATE INDEX tracks_credited_idx ON tracks (credited_artist_id) WHERE credited_artist_id IS NOT NULL;
CREATE INDEX albums_credited_idx ON albums (credited_artist_id) WHERE credited_artist_id IS NOT NULL;

-- main_artist is the artist that stands for an id, also for unknown ids.
CREATE FUNCTION main_artist(bigint) RETURNS bigint LANGUAGE sql STABLE AS
$$ SELECT coalesce((SELECT merged_into FROM artists WHERE id = $1), $1) $$;

-- artists_by_key finds the artists of folded names: the rows of that name, or,
-- only where no row has it, the artists who also go by it.
CREATE FUNCTION artists_by_key(text[]) RETURNS TABLE (key text, id bigint) LANGUAGE sql STABLE AS
$$
    SELECT a.name_key, coalesce(a.merged_into, a.id) FROM artists a WHERE a.name_key = ANY ($1)
    UNION
    SELECT k, a.id FROM artists a, unnest(string_to_array(a.alt_keys, E'\n')) AS k
     WHERE a.alt_keys IS NOT NULL AND a.merged_into IS NULL AND k = ANY ($1)
       AND NOT EXISTS (SELECT 1 FROM artists d WHERE d.name_key = k)
$$;
