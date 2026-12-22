-- Small folder images no longer beat larger covers.
--
-- Windows Media Player leaves Folder.jpg (200x200) and AlbumArt*.jpg files in
-- album folders, which the scanner preferred over larger art embedded in the
-- audio files. It now looks at the pixel size and compares a small image with
-- the other named images and the embedded art.
--
-- tracks.cover_small is true when cover_path is a folder image whose shorter
-- side is known to be below 500 px; the album's cover is taken from another of
-- its tracks then, if there is one.
--
-- Incremental scans skip unchanged files, so mtime_us = 0 makes the next scan
-- read again every track with a folder image whose album may have a small
-- cover. cover_check describes the cover in use: only a folder image or
-- embedded art known to be large enough rules a track out, the size of the
-- local file under a downloaded or retouched cover is unknown.

ALTER TABLE tracks ADD COLUMN cover_small boolean NOT NULL DEFAULT false;

UPDATE tracks t SET mtime_us = 0
 WHERE t.cover_path ~* '\.(jpe?g|png|webp)$'
   AND NOT EXISTS (SELECT 1 FROM cover_check c
                    WHERE c.album_id = t.album_id AND c.source IN ('local', 'embedded')
                      AND least(c.width, c.height) >= 500 AND c.width IS NOT NULL AND c.height IS NOT NULL);
