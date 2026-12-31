-- Acquisition: releases the download client couldn't complete, and jobs that
-- still have to be deleted at their client.
--
--   broken         the client couldn't complete the release: it stays
--                  blocklisted, the same posting on other indexers too
--   purge_pending  the job still has to be deleted at its Usenet client
ALTER TABLE downloads
    ADD COLUMN broken        boolean NOT NULL DEFAULT false,
    ADD COLUMN purge_pending boolean NOT NULL DEFAULT false;

CREATE INDEX downloads_purge_pending_idx ON downloads (client_id, id) WHERE purge_pending;

-- Failed Usenet downloads were only moved to SABnzbd's history archive: they
-- are deleted for good now. Those that failed for another reason than one of
-- Fjolka's own (or SABnzbd's duplicate detection) are broken releases.
UPDATE downloads SET
       purge_pending = true,
       broken = error NOT IN ('cancelled', 'misfit', 'single', 'incomplete', 'import_discarded',
           'the download client was removed', 'the download is gone from the client', 'not_in_complete_folder',
           'the indexer didn''t return a usable file', 'the download client refused the release',
           'Duplicate NZB', 'Doppelte NZB', 'Dubbele download', 'Dublet NZB', 'Duplicar NZB', 'Duplikátní NZB',
           'Dupliquer NZB', 'NZB duplicat', 'NZB duplicato', 'NZB כפול', 'Yinelenmiş NZB', '重复的 NZB 文件')
 WHERE status = 'failed' AND protocol = 'usenet' AND client_id IS NOT NULL AND client_ref <> '';
