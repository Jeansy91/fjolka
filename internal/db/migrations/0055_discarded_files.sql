-- Acquisition: SABnzbd never deletes the folder of a finished job, so the files
-- of Usenet downloads Fjolka gave up (incomplete, single, discarded by an
-- admin) stayed on disk. They are marked to be removed again, and Fjolka deletes
-- their folders itself where that is safe.
UPDATE downloads SET purge_pending = true
 WHERE status = 'failed' AND protocol = 'usenet' AND client_id IS NOT NULL AND client_ref <> '' AND client_path <> ''
   AND error IN ('incomplete', 'single', 'import_discarded');

-- Earlier releases that didn't fit may have been cancelled with "keep the
-- files", which wasn't recorded. They forget their folder, so it stays.
UPDATE downloads SET client_path = ''
 WHERE status = 'failed' AND protocol = 'usenet' AND error = 'misfit';
