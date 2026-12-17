-- Cover check: a background job looks at the current cover of every album and
-- flags covers that are not clean (borders, skew, low resolution, upscaled,
-- JPEG artifacts, Parental Advisory logo, explicit edition). Admins review the
-- flagged albums. The job never changes a cover or a file.
--
-- cover_check has one row per album that was checked:
--
--   fingerprint   identifies the image that was checked: the albums.art_rev, then
--                 the file it was read from (path, size, modification time; for
--                 embedded art the audio file). The row is current while the
--                 fingerprint and version match; a changed cover or file makes
--                 the album due again.
--   version       version of the checks (checkerVersion in internal/covercheck);
--                 raising it checks everything again
--   status        'ok'       no issue
--                 'flagged'  at least one issue, waiting for review
--                 'ignored'  flagged and dismissed by an admin; stays so until
--                            the cover changes
--                 'failed'   the image could not be read or decoded; error says why
--   severity      the worst issue: 'problem' or 'hint'; NULL without issues
--   width,
--   height,
--   format        size and format ('jpeg', 'png', 'webp') of the checked image
--   source        where the checked image came from: 'local' (folder image),
--                 'embedded' (tag), 'online' (downloaded) or 'retouch'
--   issues        JSON array of {code, severity, value?, sides?}
--   error         message of the failure
--   checked_at    last check
--   updated_at    last change of the row

CREATE TABLE cover_check (
    album_id    bigint PRIMARY KEY REFERENCES albums (id) ON DELETE CASCADE,
    fingerprint text NOT NULL,
    version     int NOT NULL,
    status      text NOT NULL CHECK (status IN ('ok', 'flagged', 'ignored', 'failed')),
    severity    text CHECK (severity IN ('problem', 'hint')),
    width       int,
    height      int,
    format      text,
    source      text,
    issues      jsonb NOT NULL DEFAULT '[]',
    error       text,
    checked_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX cover_check_status_idx ON cover_check (status, severity);
