-- Acquisition: videos of a release no longer count as missing songs.
--
-- Imports that wait with songs missing or another number of discs are looked at
-- again: the importer decides with the files at hand. Releases chosen by hand
-- stay as they are.
UPDATE downloads SET status = 'completed', import_report = NULL, import_retry_at = NULL, error = ''
 WHERE status = 'import_blocked' AND NOT manual AND import_release_mbid IS NULL
   AND (import_report -> 'reasons' @> '[{"code": "missing_tracks"}]'
        OR import_report -> 'reasons' @> '[{"code": "disc_mismatch"}]');
