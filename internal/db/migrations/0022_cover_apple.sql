-- Apple Music as a cover source (manual picker only).
--
-- albums.art_source gets the value 'apple': the cover is an Apple Music image
-- stored in the artwork cache dir (art_path), picked by an admin.
-- cover_retouch.base_source copies art_source, so it takes the value too.

ALTER TABLE albums DROP CONSTRAINT albums_art_source_check;
ALTER TABLE albums ADD CONSTRAINT albums_art_source_check
    CHECK (art_source IN ('local', 'caa', 'fanart', 'apple', 'retouch'));

ALTER TABLE cover_retouch DROP CONSTRAINT cover_retouch_base_source_check;
ALTER TABLE cover_retouch ADD CONSTRAINT cover_retouch_base_source_check
    CHECK (base_source IN ('local', 'caa', 'fanart', 'apple'));
