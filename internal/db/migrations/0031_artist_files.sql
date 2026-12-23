-- Artist files: artist.nfo and artist images in the artist folders of the
-- music library, the way Jellyfin and Kodi keep them.
--
-- artist_files has one row per album artist (without "Various Artists"), kept
-- up to date by the artist files job. It says which folder belongs to the
-- artist and what was found there, so a file is only read again when it
-- changed.
--
--   folder             artist folder below the library, with "/"; NULL if none
--                      was found
--   nfo_name           name of the artist.nfo on disk; NULL without one
--   nfo_stamp          folder, name, size and time of the NFO that was read
--   nfo_broken         the NFO could not be parsed
--   image_name         name of the primary image (folder.jpg, ...); NULL without
--   image_stamp        folder, name, size and time of the image that was read
--   backdrop_name      name of the backdrop image; NULL without
--   backdrop_failed_at last failed backdrop download, retried after a while
--   written_bio        hash of the biography Fjolka wrote into an NFO
--   written_genres     hash of the genres Fjolka wrote into an NFO
--   written_image      cache file name (content hash) of the image Fjolka wrote
--
-- artist_info.nfo_bio is a biography from an artist.nfo that is not Fjolka's
-- own Wikipedia text; it wins over bio_de and bio_en. image_source 'local' is a
-- picture from the artist folder; it wins over the online ones.
-- artists.mb_source 'nfo' is a MusicBrainz ID read from an artist.nfo, and
-- artist_genres.source 'nfo' are the genres of an NFO.

CREATE TABLE artist_files (
    artist_id          bigint PRIMARY KEY REFERENCES artists (id) ON DELETE CASCADE,
    folder             text,
    nfo_name           text,
    nfo_stamp          text,
    nfo_broken         boolean NOT NULL DEFAULT false,
    image_name         text,
    image_stamp        text,
    backdrop_name      text,
    backdrop_failed_at timestamptz,
    written_bio        text,
    written_genres     text,
    written_image      text
);

ALTER TABLE artist_info ADD COLUMN nfo_bio text;

ALTER TABLE artist_info
    DROP CONSTRAINT artist_info_image_source_check,
    ADD CONSTRAINT artist_info_image_source_check CHECK (image_source IN ('fanart', 'wikipedia', 'local'));

ALTER TABLE artists
    DROP CONSTRAINT artists_mb_source_check,
    ADD CONSTRAINT artists_mb_source_check CHECK (mb_source IN ('tags', 'matched', 'manual', 'nfo'));

ALTER TABLE artist_genres
    DROP CONSTRAINT artist_genres_source_check,
    ADD CONSTRAINT artist_genres_source_check CHECK (source IN ('musicbrainz', 'lastfm', 'nfo'));
