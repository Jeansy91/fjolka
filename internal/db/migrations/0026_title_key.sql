-- title_key is the folded title alone (textnorm.Fold), for the search filters
-- that must only match titles. The scanner fills it, and existing rows are
-- filled at startup. No index: search_key, which contains the title, is the
-- indexed condition.
ALTER TABLE tracks ADD COLUMN title_key text NOT NULL DEFAULT '';
ALTER TABLE albums ADD COLUMN title_key text NOT NULL DEFAULT '';
