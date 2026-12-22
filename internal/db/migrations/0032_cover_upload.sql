-- Own cover uploads.
--
-- albums.art_source gets the value 'upload': the cover is a picture an admin
-- uploaded, stored in the artwork cache dir (art_path), with art_url NULL.
-- cover_retouch.base_source copies art_source, so it takes the value too.

ALTER TABLE albums DROP CONSTRAINT albums_art_source_check;
ALTER TABLE albums ADD CONSTRAINT albums_art_source_check
    CHECK (art_source IN ('local', 'caa', 'fanart', 'apple', 'upload', 'retouch'));

ALTER TABLE cover_retouch DROP CONSTRAINT cover_retouch_base_source_check;
ALTER TABLE cover_retouch ADD CONSTRAINT cover_retouch_base_source_check
    CHECK (base_source IN ('local', 'caa', 'fanart', 'apple', 'upload'));
