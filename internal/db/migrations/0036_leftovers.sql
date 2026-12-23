-- Leftovers: music in the downloads folder that no download of Fjolka owns.
-- A scan groups the files into album-like items, matches them to MusicBrainz
-- and compares them with the library; it changes no file. An admin's call
-- imports items or moves them to <downloads folder>/.fjolka-trash.
--
--   root, dir     downloads folder and folder of the item (both absolute)
--   item_key      root, folder and album of the item
--   files         [{path (below root), size, mtime (ns)}] as the scan saw them
--   status        new (not looked up yet), open, queued, importing, imported,
--                 trashed, ignored
--   verdict       fits, better, duplicate, unsure, unknown, in_use or ''
--   looked_up     MusicBrainz was asked; an unchanged item is not asked again
--   format, best_format  the worst and the best quality of the files;
--                 best_format is '' when one file's quality is unknown
--   auto, pairs, quality  of the matched release
--   import_dir, summary   what an interrupted import was about to write
--   trash_files   [{path, size, mtime}] moved to the trash
CREATE TABLE leftover_items (
    id                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    root               text NOT NULL,
    dir                text NOT NULL,
    item_key           text NOT NULL,
    files              jsonb NOT NULL DEFAULT '[]',
    sig                text NOT NULL DEFAULT '',
    file_count         integer NOT NULL DEFAULT 0,
    size               bigint NOT NULL DEFAULT 0,
    duration_ms        bigint NOT NULL DEFAULT 0,
    format             text NOT NULL DEFAULT '',
    best_format        text NOT NULL DEFAULT '',
    unreadable         integer NOT NULL DEFAULT 0,
    artist             text NOT NULL DEFAULT '',
    album              text NOT NULL DEFAULT '',
    year               integer NOT NULL DEFAULT 0,
    status             text NOT NULL DEFAULT 'new'
                       CHECK (status IN ('new', 'open', 'queued', 'importing', 'imported', 'trashed', 'ignored')),
    verdict            text NOT NULL DEFAULT ''
                       CHECK (verdict IN ('', 'fits', 'better', 'duplicate', 'unsure', 'unknown', 'in_use')),
    looked_up          boolean NOT NULL DEFAULT false,
    release_group_mbid uuid,
    release_mbid       uuid,
    match_artist       text NOT NULL DEFAULT '',
    match_album        text NOT NULL DEFAULT '',
    match_date         text NOT NULL DEFAULT '',
    auto               boolean NOT NULL DEFAULT false,
    pairs              integer NOT NULL DEFAULT 0,
    quality            double precision NOT NULL DEFAULT 0,
    report             jsonb,
    library_album_id   bigint,
    library_tracks     integer NOT NULL DEFAULT 0,
    library_format     text NOT NULL DEFAULT '',
    error              text NOT NULL DEFAULT '',
    error_detail       text NOT NULL DEFAULT '',
    queued_at          timestamptz,
    retry_at           timestamptz,
    import_dir         text NOT NULL DEFAULT '',
    summary            jsonb,
    trash_files        jsonb,
    seen_scan          bigint NOT NULL DEFAULT 0,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);
-- Imported and trashed items are history: the same key may show up again.
CREATE UNIQUE INDEX leftover_items_key_idx ON leftover_items (item_key) WHERE status NOT IN ('imported', 'trashed');
CREATE INDEX leftover_items_list_idx ON leftover_items (status, verdict);

-- The one scan: status running, paused, done or failed; phase files or match.
CREATE TABLE leftover_scan (
    id           integer PRIMARY KEY CHECK (id = 1),
    seq          bigint NOT NULL DEFAULT 0,
    status       text NOT NULL CHECK (status IN ('running', 'paused', 'done', 'failed')),
    phase        text NOT NULL DEFAULT 'files' CHECK (phase IN ('files', 'match')),
    done         integer NOT NULL DEFAULT 0,
    total        integer NOT NULL DEFAULT 0,
    busy         integer NOT NULL DEFAULT 0,
    bad_names    integer NOT NULL DEFAULT 0,
    error        text NOT NULL DEFAULT '',
    clients_down text[] NOT NULL DEFAULT '{}',
    started_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz
);
