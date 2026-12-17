-- New music for the mixes: people without request limits get albums of their
-- weekly list downloaded automatically, and the mixes and radios play them.
--
-- users.discovery_fetch: the person's switch "load new music for my mixes
-- automatically". It only has an effect for people without request limits
-- (approval never, no weekly quota; admins always) and with downloads set up.
--
-- wanted_albums.source gets 'discovery': the album was added from the weekly
-- list of the person in requested_by. It has no request row, so it counts
-- against no quota and needs no approval.
ALTER TABLE users
    ADD COLUMN discovery_fetch boolean NOT NULL DEFAULT true;

ALTER TABLE wanted_albums DROP CONSTRAINT wanted_albums_source_check;
ALTER TABLE wanted_albums
    ADD CONSTRAINT wanted_albums_source_check CHECK (source IN ('request', 'new_release', 'upgrade', 'upgrade_manual', 'discovery'));
