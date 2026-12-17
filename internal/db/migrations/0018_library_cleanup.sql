-- Library cleanup: a background scan looks at the files already in the library
-- (names against the template, junk tags, doubled tag containers, lyrics in the
-- tags, covers, orphaned lyrics files, empty folders) and stores what it would
-- change as a plan. The scan never changes a file. Admins review the plan and
-- apply it, category by category, from the web app.
--
-- cleanup_scans: the plan in progress or finished. Only the newest is kept.
--   phase     'names' (current artist names, for the folder part of the template),
--             'tracks' (one file at a time, in the order of tracks.id), 'folders'
--             (orphaned files, empty folders, covers), 'done'
--   cursor    last tracks.id handled; a paused or interrupted scan goes on from there
--   total/done  tracks to look at / looked at
--   skipped   tracks that could not be judged (outside the library, missing, unreadable)
--   status    'scanning', 'paused' (stopped by an admin or by a restart), 'ready', 'failed'
--
-- cleanup_items: one row per finding.
--   category  rename, tags, containers, lyrics, cover, orphans, folders
--   track_id  the track of a per-file finding; the file is looked up by it when
--             the item is applied, so an earlier rename can't make it stale
--   path      the file or folder below the library folder, with "/"
--   detail    JSON for the preview (before and after, tag keys, problems)
--   status    pending, applied, ignored (by an admin), failed (error says why), skipped
--
-- cleanup_runs: every application of items, with its undo log in cleanup_undo.
--   scan_id   kept as NULL when the scan is replaced, the undo log stays
--   kind      'apply', 'undo'
--
-- cleanup_undo: what a run did, in order, so it can be reverted:
--   rename (old_path, new_path), tags (data: the removed tags), lyrics_file (new_path:
--   the .lrc that was created), trash (old_path, new_path inside .fjolka-trash),
--   rmdir (old_path: an empty folder that was removed).
--   Paths are below the library folder.

CREATE TABLE cleanup_scans (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    status       text NOT NULL CHECK (status IN ('scanning', 'paused', 'ready', 'failed')),
    phase        text NOT NULL DEFAULT 'names' CHECK (phase IN ('names', 'tracks', 'folders', 'done')),
    check_cover  boolean NOT NULL DEFAULT false,
    cursor       bigint NOT NULL DEFAULT 0,
    total        integer NOT NULL DEFAULT 0,
    done         integer NOT NULL DEFAULT 0,
    skipped      integer NOT NULL DEFAULT 0,
    folders_seen integer NOT NULL DEFAULT 0,
    error        text NOT NULL DEFAULT '',
    started_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz
);

CREATE TABLE cleanup_items (
    id       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    scan_id  bigint NOT NULL REFERENCES cleanup_scans (id) ON DELETE CASCADE,
    category text NOT NULL CHECK (category IN ('rename', 'tags', 'containers', 'lyrics', 'cover', 'orphans', 'folders')),
    track_id bigint,
    path     text NOT NULL,
    detail   jsonb NOT NULL DEFAULT '{}',
    status   text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'applied', 'ignored', 'failed', 'skipped')),
    error    text NOT NULL DEFAULT '',
    run_id   bigint
);
CREATE INDEX cleanup_items_list_idx ON cleanup_items (scan_id, category, status, id);

CREATE TABLE cleanup_runs (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    scan_id     bigint REFERENCES cleanup_scans (id) ON DELETE SET NULL,
    kind        text NOT NULL DEFAULT 'apply' CHECK (kind IN ('apply', 'undo')),
    category    text NOT NULL,
    status      text NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'done', 'undone', 'failed')),
    total       integer NOT NULL DEFAULT 0,
    done        integer NOT NULL DEFAULT 0,
    failed      integer NOT NULL DEFAULT 0,
    summary     jsonb NOT NULL DEFAULT '{}',
    started_at  timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    undone_at   timestamptz
);

CREATE TABLE cleanup_undo (
    id       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id   bigint NOT NULL REFERENCES cleanup_runs (id) ON DELETE CASCADE,
    item_id  bigint,
    op       text NOT NULL CHECK (op IN ('rename', 'tags', 'lyrics_file', 'trash', 'rmdir')),
    old_path text NOT NULL DEFAULT '',
    new_path text NOT NULL DEFAULT '',
    data     jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX cleanup_undo_run_idx ON cleanup_undo (run_id, id);
