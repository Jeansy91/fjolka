-- Marks music stored in a lossless format, for the badge in the library.
--
-- tracks.lossless follows from format (the file extension) and codec (what the
-- scanner read: 'alac' or 'aac' in MP4, 'pcm' in uncompressed WAV and AIFF,
-- 'flac' in Ogg), so it is computed by the database. WAV and AIFF with a
-- compressing codec are lossy. An unknown codec counts as lossy.
ALTER TABLE tracks ADD COLUMN lossless boolean NOT NULL GENERATED ALWAYS AS (
    coalesce(
        lower(format) IN ('flac', 'wv', 'ape', 'dsf')
        OR (lower(format) IN ('ogg', 'oga') AND lower(codec) = 'flac')
        OR (lower(format) IN ('m4a', 'mp4') AND (lower(codec) LIKE '%alac%' OR lower(codec) LIKE '%lossless%'))
        OR (lower(format) IN ('wav', 'aif', 'aiff') AND lower(codec) = 'pcm')
        OR (lower(format) = 'wma' AND lower(codec) LIKE '%lossless%'),
        false)
) STORED;

-- albums.lossless says that every track is lossless. The scanner keeps it up to
-- date.
ALTER TABLE albums ADD COLUMN lossless boolean NOT NULL DEFAULT false;

UPDATE albums a
   SET lossless = true
  FROM (SELECT album_id FROM tracks GROUP BY album_id HAVING bool_and(lossless)) s
 WHERE a.id = s.album_id;
