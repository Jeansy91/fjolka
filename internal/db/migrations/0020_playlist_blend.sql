-- Discoveries in playlists: fitting songs that are not in a playlist get
-- mixed in while it plays and are shown between its songs.
--
-- users.playlist_blend: how many suggestions a person wants, 0 (off), 1 (few:
-- one after every 5 playlist songs), 2 (some: after every 3) or 3 (many:
-- after every 2). Stored on the server so it follows the person from device
-- to device.
--
-- playlists.blend: switch per playlist. Suggestions are never stored in the
-- playlist; only what a person adds becomes an entry.
ALTER TABLE users
    ADD COLUMN playlist_blend smallint NOT NULL DEFAULT 1 CHECK (playlist_blend BETWEEN 0 AND 3);

ALTER TABLE playlists
    ADD COLUMN blend boolean NOT NULL DEFAULT true;
