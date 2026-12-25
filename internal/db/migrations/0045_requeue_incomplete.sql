-- Acquisition: a downloaded album with songs missing is deleted and searched
-- again (setting "import.delete_incomplete", on by default).
--
-- Imports that wait with songs missing are looked at again: the importer
-- decides with the files at hand. Releases chosen by hand stay as they are.
UPDATE downloads SET status = 'completed', import_report = NULL, import_retry_at = NULL, error = ''
 WHERE status = 'import_blocked' AND NOT manual AND import_release_mbid IS NULL
   AND import_report -> 'reasons' @> '[{"code": "missing_tracks"}]';
