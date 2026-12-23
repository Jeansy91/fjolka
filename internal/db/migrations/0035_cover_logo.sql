-- "Clean" covers are about the picture, not about the edition.
--
-- A wanted cover is one without the Parental Advisory (or another) logo. Fjolka
-- took the edition of a release for that: a release marked "clean", "edited" or
-- "explicit" (or Apple's "cleaned"/"explicit") set art_clean, although the
-- edition of the audio says nothing certain about the image.
--
-- albums.art_clean now means: true = the image is known to have no Parental
-- Advisory logo (a text says so, or it was retouched), false = a text says it
-- has one, NULL = unknown.
--
-- The stored values came mostly from editions and can't be told apart, so they
-- are forgotten; retouched covers really are logo-free and keep theirs. The
-- cover check no longer reports "explicit_edition": the issue is removed from
-- the stored results, which saves checking every cover again.

UPDATE albums SET art_clean = NULL
 WHERE art_source IS DISTINCT FROM 'retouch' AND art_clean IS NOT NULL;

-- The covers retouching started from, restored by undo.
UPDATE cover_retouch SET base_clean = NULL WHERE base_clean IS NOT NULL;

WITH rest AS (
    SELECT c.album_id,
           coalesce((SELECT jsonb_agg(i.issue ORDER BY i.n)
                       FROM jsonb_array_elements(c.issues) WITH ORDINALITY AS i (issue, n)
                      WHERE i.issue ->> 'code' <> 'explicit_edition'), '[]') AS issues
      FROM cover_check c
     WHERE c.issues @> '[{"code": "explicit_edition"}]'
)
UPDATE cover_check c
   SET issues = r.issues,
       severity = CASE WHEN r.issues @> '[{"severity": "problem"}]' THEN 'problem'
                       WHEN r.issues @> '[{"severity": "hint"}]' THEN 'hint' END,
       status = CASE WHEN c.status IN ('flagged', 'ignored') AND r.issues = '[]' THEN 'ok' ELSE c.status END,
       updated_at = now()
  FROM rest r
 WHERE c.album_id = r.album_id;
