-- Library cleanup: an MP3 whose only tag problems are an ID3v2.3 tag and an
-- ID3v1 block is no finding any more, as ordinary players read both. The open
-- findings of that kind in the present plan are set aside; they show under
-- "Ignoriert" and can be put back.

UPDATE cleanup_items SET status = 'ignored', error = ''
 WHERE category = 'containers' AND status IN ('pending', 'failed')
   AND detail ->> 'format' = 'mp3'
   AND jsonb_path_exists(detail, '$.problems[*]')
   AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(detail -> 'problems') p
                    WHERE NOT (p ->> 'code' = 'id3v1' OR (p ->> 'code' = 'id3v2_version' AND p ->> 'detail' = '2.3')));
