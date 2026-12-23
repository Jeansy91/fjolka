-- File and folder names use the year an album first came out, and the library
-- cleanup fills in tags that are missing.
--
-- albums.original_date: the first release date of the album ('1997', '1997-05'
-- or '1997-05-21', '' when unknown), determined by the cleanup scan in its
-- phase 'years'. The new cleanup category 'fill' adds missing tags.
--
-- The numbers 0026 to 0029 are reserved for other changes.

ALTER TABLE albums ADD COLUMN original_date text NOT NULL DEFAULT '';

ALTER TABLE cleanup_items
    DROP CONSTRAINT cleanup_items_category_check,
    ADD CONSTRAINT cleanup_items_category_check
        CHECK (category IN ('rename', 'fill', 'tags', 'containers', 'lyrics', 'cover', 'orphans', 'folders'));

ALTER TABLE cleanup_scans
    DROP CONSTRAINT cleanup_scans_phase_check,
    ADD CONSTRAINT cleanup_scans_phase_check
        CHECK (phase IN ('names', 'years', 'tracks', 'folders', 'done'));

-- A stored template that is the old default becomes the new one; own templates stay.
UPDATE settings
   SET value = '{albumartist_current}/{album} ({original_year})/{disc-}{track:02} {title}.{ext}', updated_at = now()
 WHERE key = 'import.template' AND value = '{albumartist_current}/{album} ({year})/{disc-}{track:02} {title}.{ext}';

-- A stored removal list gets the new default entries (audio properties kept as
-- text), as far as they are missing and the list stays within its 500 entries.
UPDATE settings
   SET value = (value::jsonb || coalesce((
           SELECT jsonb_agg(n.entry ORDER BY n.ord)
             FROM (SELECT a.entry, a.ord
                     FROM unnest(ARRAY['BITDEPTH', 'BIT DEPTH', 'BIT_DEPTH', 'BITSPERSAMPLE', 'BITS PER SAMPLE',
                                       'SAMPLERATE', 'SAMPLE RATE', 'SAMPLE_RATE', 'SAMPLINGRATE', 'SAMPLING RATE',
                                       'SAMPLING_RATE', 'SAMPLEFREQUENCY', 'BITRATE', 'CHANNELS', 'CODEC'])
                          WITH ORDINALITY AS a (entry, ord)
                    WHERE NOT EXISTS (SELECT 1 FROM jsonb_array_elements_text(settings.value::jsonb) AS e (have)
                                       WHERE upper(e.have) = a.entry)
                    ORDER BY a.ord
                    LIMIT greatest(500 - jsonb_array_length(settings.value::jsonb), 0)) AS n
       ), '[]'::jsonb))::text,
       updated_at = now()
 WHERE key = 'import.tag_remove' AND value LIKE '[%';
