-- Library cleanup: renames that a dying server must not leave half done.
--
-- cleanup_renames holds the intent of a rename until disk, database and lyrics
-- files agree again, so the next start can finish or revert it:
--   temp_path <> ''  a change of case only, which takes two steps through this
--                    temporary name (file systems that ignore the case)
--   temp_path = ''   an audio file and its lyrics files moving together, or
--                    (new_path in the trash) a duplicate being discarded
-- Paths are below the library folder.
CREATE TABLE cleanup_renames (
    id        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    old_path  text NOT NULL,
    temp_path text NOT NULL,
    new_path  text NOT NULL,
    is_dir    boolean NOT NULL
);

-- rename_dir (old_path, new_path): a folder whose name changed its case.
-- Duplicates, after the file not kept went to the trash ('trash'):
--   merge   data: the track of that file as it was, and what pointed at it
--           before it moved to the track of the kept file
--   repath  the kept file had no track, so this one took over its path
ALTER TABLE cleanup_undo DROP CONSTRAINT cleanup_undo_op_check;
ALTER TABLE cleanup_undo ADD CONSTRAINT cleanup_undo_op_check
    CHECK (op IN ('rename', 'rename_dir', 'tags', 'lyrics_file', 'trash', 'rmdir', 'merge', 'repath'));
