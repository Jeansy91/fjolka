-- Library cleanup: singles whose songs are all on an album are removed.
--
-- cleanup_items.category 'singles': the preview of the scan, one row per
-- single (detail: the single and the album each of its songs is on).
--
-- cleanup_runs.kind 'auto': one single that was removed on its own after an
-- import. It has no items; its undo log restores it. status 'undone' says an
-- admin restored it, and it is not removed automatically again.
--
-- singles_queue: album folders that arrived by an import and still have to be
-- looked at. Durable, so a restart loses none.
--   tries     failed attempts; a busy server doesn't count

ALTER TABLE cleanup_items
    DROP CONSTRAINT cleanup_items_category_check,
    ADD CONSTRAINT cleanup_items_category_check
        CHECK (category IN ('rename', 'singles', 'fill', 'tags', 'containers', 'lyrics', 'cover', 'orphans', 'folders'));

ALTER TABLE cleanup_runs
    DROP CONSTRAINT cleanup_runs_kind_check,
    ADD CONSTRAINT cleanup_runs_kind_check CHECK (kind IN ('apply', 'undo', 'auto'));

CREATE TABLE singles_queue (
    id       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    dir      text NOT NULL,
    tries    integer NOT NULL DEFAULT 0,
    added_at timestamptz NOT NULL DEFAULT now()
);
