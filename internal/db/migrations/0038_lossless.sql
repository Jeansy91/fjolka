-- Marks music stored in a lossless format, for the badge in the library.
--
-- tracks.lossless is the display name of the type ('FLAC', 'ALAC', 'WAV',
-- 'AIFF', 'WavPack', 'APE', 'WMA Lossless', 'DSD'), NULL for lossy files. It follows
-- from format (the file extension) and codec (what the scanner read: 'alac' or
-- 'aac' in MP4, 'pcm' in uncompressed WAV and AIFF, 'flac' in Ogg), so it is
-- computed by the database. WAV and AIFF with a compressing codec are lossy.
ALTER TABLE tracks ADD COLUMN lossless text GENERATED ALWAYS AS (
    CASE
        WHEN lower(format) = 'flac' THEN 'FLAC'
        WHEN lower(format) IN ('ogg', 'oga') AND lower(codec) = 'flac' THEN 'FLAC'
        WHEN lower(format) IN ('m4a', 'mp4') AND (lower(codec) LIKE '%alac%' OR lower(codec) LIKE '%lossless%') THEN 'ALAC'
        WHEN lower(format) = 'wav' AND lower(codec) = 'pcm' THEN 'WAV'
        WHEN lower(format) IN ('aif', 'aiff') AND lower(codec) = 'pcm' THEN 'AIFF'
        WHEN lower(format) = 'wv' THEN 'WavPack'
        WHEN lower(format) = 'ape' THEN 'APE'
        WHEN lower(format) = 'dsf' THEN 'DSD'
        WHEN lower(format) = 'wma' AND lower(codec) LIKE '%lossless%' THEN 'WMA Lossless'
    END
) STORED;

-- albums.lossless is NULL unless every track is lossless, the type they share,
-- or 'mixed' when they differ. The scanner keeps it up to date.
ALTER TABLE albums ADD COLUMN lossless text;

UPDATE albums a
   SET lossless = s.lossless
  FROM (SELECT album_id,
               CASE WHEN count(lossless) < count(*) THEN NULL
                    WHEN min(lossless) = max(lossless) THEN min(lossless)
                    ELSE 'mixed'
               END AS lossless
          FROM tracks GROUP BY album_id) s
 WHERE a.id = s.album_id;
