-- The logo detector of the retouch service gets better, so "no logo" is only as
-- good as the detector that said it.
--
-- cover_retouch.detector is the version of the detector that gave the result
-- (the "detector" of the service's /health). A 'none' row of an older version
-- than the running service's is looked at again; other decisions stay. Rows from
-- before this column, and services that don't report a version, count as 1.

ALTER TABLE cover_retouch ADD COLUMN detector int NOT NULL DEFAULT 1;
