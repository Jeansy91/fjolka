-- "Timmy Trumpet x R3HAB" and "Timmy Trumpet x Gabry Ponte" are two artists
-- rows that share a singer. Radios and mixes keep the songs of one artist
-- apart, so they have to know the single artists of such joint credits.
--
-- tag_mbids are all MusicBrainz artist IDs in the tags of a song with this
-- credit, NULL when the tags have none. credit_ids are the single artists of a
-- joint credit, NULL for an ordinary artist: positive ones are artists.id,
-- negative ones stand for an artist without a row of its own (a hash). Package
-- artistnames fills them. Both may be NULL, also because undo snapshots of
-- older versions don't have them.
ALTER TABLE artists
    ADD COLUMN tag_mbids  uuid[],
    ADD COLUMN credit_ids bigint[];

-- Incremental scans skip unchanged files, so mtime_us = 0 makes the next scan
-- read again the songs whose credit may be a joint one, for their IDs.
UPDATE tracks t SET mtime_us = 0
  FROM artists a
 WHERE a.id = coalesce(t.credited_artist_id, t.artist_id)
   AND a.name ~* '[,;&+/×]|\m(x|feat|ft|featuring|vs|and|und|with)\M';
