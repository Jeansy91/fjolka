-- EPs whose songs are all on an album can be removed from the library like
-- singles, and are not downloaded automatically.
--
-- cleanup_items.category 'eps': the preview of the scan, one row per EP, with
-- the same detail as 'singles'. An EP that is removed on its own after an
-- import is a run of kind 'auto', category 'eps'.
--
-- skipped_eps: EPs that automatic jobs must not fetch (again). A request of a
-- person, an import or "load anyway" removes the entry.
--   albums    [{"id", "title"}]: the albums of the library that have the songs
--   removed   the cleanup took the EP out of the library; false: it was never
--             downloaded, and admins see it in the list of skipped EPs
--   run_id    for removed ones the cleanup run, whose undo removes the entry.
--             No reference: old runs are dropped, the entry stays.

ALTER TABLE cleanup_items
    DROP CONSTRAINT cleanup_items_category_check,
    ADD CONSTRAINT cleanup_items_category_check
        CHECK (category IN ('rename', 'singles', 'eps', 'fill', 'tags', 'containers', 'lyrics', 'cover', 'orphans', 'folders'));

CREATE TABLE skipped_eps (
    release_group_mbid uuid PRIMARY KEY,
    title              text NOT NULL DEFAULT '',
    artist_mbid        uuid,
    artist_name        text NOT NULL DEFAULT '',
    first_release_date text NOT NULL DEFAULT '',
    albums             jsonb NOT NULL DEFAULT '[]',
    removed            boolean NOT NULL DEFAULT false,
    run_id             bigint,
    skipped_at         timestamptz NOT NULL DEFAULT now()
);
