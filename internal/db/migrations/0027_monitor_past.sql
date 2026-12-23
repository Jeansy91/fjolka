-- Older albums of monitored artists: besides new releases, the albums an artist
-- released before can be loaded too.
--
--   monitored_artists.monitor_past    the older albums are wanted as well
--   monitored_artists.past_loaded_at  when the back catalogue was queued; NULL =
--                                     not yet, the release check does it next
--   requests.past                     artist requests: the older albums are
--                                     wanted too
ALTER TABLE monitored_artists
    ADD COLUMN monitor_past   boolean NOT NULL DEFAULT false,
    ADD COLUMN past_loaded_at timestamptz;
ALTER TABLE requests ADD COLUMN past boolean NOT NULL DEFAULT false;

-- wanted_albums.source gets 'catalog': an older album of a monitored artist.
-- It has no request row and is searched only when no other album is due.
ALTER TABLE wanted_albums DROP CONSTRAINT wanted_albums_source_check;
ALTER TABLE wanted_albums
    ADD CONSTRAINT wanted_albums_source_check CHECK (source IN ('request', 'new_release', 'upgrade', 'upgrade_manual', 'discovery', 'playlist', 'catalog'));
