-- Admins delete albums from the library.
--
-- cleanup_runs.kind 'delete': one album an admin deleted. Its files are in the
-- trash, and cleanup_undo holds what restores it:
--   trash   one file, as for the other runs
--   album   data: the rows of the album, its tracks and the artists that went
--           with it, and everything that pointed at them and isn't rebuilt
-- status 'done' can be restored until the trash is emptied, 'undone' says it
-- was restored, 'failed' that the deletion did not happen.
--
-- deleted_albums: release groups that automatic jobs must not fetch again. A
-- request of a person, an import or a restore removes the entry.

ALTER TABLE cleanup_runs
    DROP CONSTRAINT cleanup_runs_kind_check,
    ADD CONSTRAINT cleanup_runs_kind_check CHECK (kind IN ('apply', 'undo', 'auto', 'delete'));

ALTER TABLE cleanup_undo DROP CONSTRAINT cleanup_undo_op_check;
ALTER TABLE cleanup_undo ADD CONSTRAINT cleanup_undo_op_check
    CHECK (op IN ('rename', 'rename_dir', 'tags', 'lyrics_file', 'trash', 'rmdir', 'merge', 'repath', 'album'));

CREATE TABLE deleted_albums (
    release_group_mbid uuid PRIMARY KEY,
    title              text NOT NULL DEFAULT '',
    artist_name        text NOT NULL DEFAULT '',
    deleted_by         bigint REFERENCES users (id) ON DELETE SET NULL,
    deleted_at         timestamptz NOT NULL DEFAULT now()
);
