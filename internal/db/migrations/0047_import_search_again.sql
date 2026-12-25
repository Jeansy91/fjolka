-- Playlist import: a person can have the songs that aren't there searched
-- again. search_requested stays set until the missing albums were asked for
-- once, also when fetch_missing is off.
ALTER TABLE playlist_imports ADD COLUMN search_requested boolean NOT NULL DEFAULT false;
