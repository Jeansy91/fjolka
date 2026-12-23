-- Acquisition: a downloaded release that doesn't fit makes room for the next one.
--
-- One more download state:
--
--   set_aside  the release doesn't fit (a track is missing ...); its files are
--              kept while the next release is tried. It is deliberately not part
--              of downloads_active_idx, so another download of the album can be
--              live at the same time.
ALTER TABLE downloads DROP CONSTRAINT downloads_status_check;
ALTER TABLE downloads ADD CONSTRAINT downloads_status_check
    CHECK (status IN ('queued', 'downloading', 'completed', 'importing', 'import_blocked', 'set_aside', 'failed', 'imported'));

-- Blocked imports are looked at again: the matching reads scene names better now.
UPDATE downloads SET status = 'completed', import_report = NULL, import_retry_at = NULL, error = ''
 WHERE status = 'import_blocked';
