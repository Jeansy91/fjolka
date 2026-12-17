-- Optional retouching of album covers (removes the "Parental Advisory" logo).
--
-- An external service finds the logo and paints over it. Nothing is applied
-- without an admin confirming it for the album, and the original cover is kept
-- so it can be restored.
--
-- albums.art_source gets the value 'retouch': the cover is the retouched image
-- stored in the artwork cache dir (art_path).
--
-- cover_retouch has one row per album that was looked at:
--
--   status             'none'     no logo found
--                      'found'    logo found, no retouched image yet
--                      'ready'    retouched image rendered, waiting for review
--                      'accepted' applied: albums.art_source is 'retouch'
--                      'rejected' discarded by an admin, or restored after accepting
--                      'failed'   the service failed; error says why
--   box_x, box_y,
--   box_w, box_h       the logo rectangle in pixels of the base cover (NULL for
--                      'none'); score is the detector's confidence 0..1
--   image_path         file name of the retouched PNG/JPEG in the artwork cache
--                      dir (NULL until rendered)
--   base_*             the album's art state before the retouch was applied:
--                      art_source, art_path, art_url, art_release_mbid, art_clean,
--                      art_manual and art_checked_at, copied so that restoring
--                      puts back exactly the original. base_source NULL means
--                      "nothing decided", like albums.art_source.
--   base_rev           albums.art_rev the row is valid for. When the cover changes
--                      later (art_rev differs) the row is stale and the album is
--                      looked at again. After accept and restore it holds the
--                      new art_rev, so the decision stays valid.
--   error              message of the last failure
--   checked_at         last detection
--   updated_at         last change of the row

ALTER TABLE albums DROP CONSTRAINT albums_art_source_check;
ALTER TABLE albums ADD CONSTRAINT albums_art_source_check
    CHECK (art_source IN ('local', 'caa', 'fanart', 'retouch'));

CREATE TABLE cover_retouch (
    album_id          bigint PRIMARY KEY REFERENCES albums (id) ON DELETE CASCADE,
    status            text NOT NULL CHECK (status IN ('none', 'found', 'ready', 'accepted', 'rejected', 'failed')),
    base_source       text CHECK (base_source IN ('local', 'caa', 'fanart')),
    base_path         text,
    base_url          text,
    base_release_mbid uuid,
    base_clean        boolean,
    base_manual       boolean NOT NULL DEFAULT false,
    base_checked_at   timestamptz,
    base_rev          int NOT NULL,
    box_x             int,
    box_y             int,
    box_w             int,
    box_h             int,
    score             real,
    image_path        text,
    error             text,
    checked_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX cover_retouch_status_idx ON cover_retouch (status);
