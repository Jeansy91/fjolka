-- Online cover art and a small key/value table for server-wide settings.
--
-- Albums keep their local cover in cover_path (set by the scanner). The art_*
-- columns describe the decision of the artwork job or of an admin:
--
--   art_source          NULL    nothing decided: the local cover (if any) is used
--                       'local' the local cover was chosen on purpose
--                       'caa'   a Cover Art Archive image, stored in the cache
--                       'fanart' a fanart.tv image, stored in the cache
--   art_manual          true when an admin picked it; the job never replaces it
--   art_path            file name inside the artwork cache dir (online art only)
--   art_url             where the image came from
--   art_release_mbid    MusicBrainz release the image belongs to (Cover Art Archive)
--   art_clean           true = marked clean, false = marked explicit, NULL = unknown
--   art_checked_at      last time the job looked for art; unknowns are retried later
--   art_rev             grows with every change; part of the cover URL so
--                       browsers fetch the new image

ALTER TABLE albums
    ADD COLUMN art_source       text CHECK (art_source IN ('local', 'caa', 'fanart')),
    ADD COLUMN art_manual       boolean NOT NULL DEFAULT false,
    ADD COLUMN art_path         text,
    ADD COLUMN art_url          text,
    ADD COLUMN art_release_mbid uuid,
    ADD COLUMN art_clean        boolean,
    ADD COLUMN art_checked_at   timestamptz,
    ADD COLUMN art_rev          int NOT NULL DEFAULT 0;

-- Work queue of the artwork job.
CREATE INDEX albums_art_todo_idx ON albums (id)
    WHERE release_group_mbid IS NOT NULL AND NOT art_manual;

CREATE TABLE settings (
    key        text PRIMARY KEY,
    value      text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
