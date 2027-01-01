-- Acquisition: "Remove from the client after the import" only moved imported
-- Usenet downloads to SABnzbd's history archive, and a removal that failed was
-- never repeated. With that setting or "Delete from the SABnzbd history" on,
-- the imported downloads are marked to be deleted for good. Only the entry at
-- the client goes, no folder.
UPDATE downloads SET purge_pending = true
 WHERE status = 'imported' AND protocol = 'usenet' AND client_id IS NOT NULL AND client_ref <> ''
   AND EXISTS (SELECT 1 FROM settings
                WHERE key IN ('import.remove_from_client', 'import.clear_history') AND value = '1');
