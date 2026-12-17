-- Acquisition, part 3: import finished downloads into the library.
--
-- Fjolka and a download client often run in different containers, so a
-- client can map the path it reports to the path Fjolka sees:
--
--   remote_path  folder as the client sees it, for example /downloads
--   local_path   the same folder as Fjolka sees it, for example /data/downloads
--
-- Both empty means no mapping.
ALTER TABLE download_clients
    ADD COLUMN remote_path text NOT NULL DEFAULT '',
    ADD COLUMN local_path  text NOT NULL DEFAULT '';

-- Two more download states:
--
--   importing       the importer works on it (reset to completed after a crash)
--   import_blocked  the importer is not sure; an admin decides (see import_report)
--
-- Both count as live, so an album still has at most one download at a time.
ALTER TABLE downloads DROP CONSTRAINT downloads_status_check;
ALTER TABLE downloads ADD CONSTRAINT downloads_status_check
    CHECK (status IN ('queued', 'downloading', 'completed', 'importing', 'import_blocked', 'failed', 'imported'));
DROP INDEX downloads_active_idx;
CREATE UNIQUE INDEX downloads_active_idx ON downloads (release_group_mbid)
    WHERE status IN ('queued', 'downloading', 'completed', 'importing', 'import_blocked');

--   import_release_mbid  release an admin chose for the import; NULL = the best match
--   import_report        why the import is blocked and what was compared (JSON)
--   import_dir           album folder in the library while importing; a repeated
--                        run after a crash may replace the files it finds there
--   import_retry_at      when a temporary problem (MusicBrainz down, library not
--                        writable) is tried again
--   imported_at          when the files were placed in the library
--   import_summary       what the import did besides placing files: tags cleaned,
--                        cover, lyrics (JSON)
ALTER TABLE downloads
    ADD COLUMN import_release_mbid uuid,
    ADD COLUMN import_report       jsonb,
    ADD COLUMN import_dir          text NOT NULL DEFAULT '',
    ADD COLUMN import_retry_at     timestamptz,
    ADD COLUMN imported_at         timestamptz,
    ADD COLUMN import_summary      jsonb;
CREATE INDEX downloads_import_idx ON downloads (id) WHERE status = 'completed';
