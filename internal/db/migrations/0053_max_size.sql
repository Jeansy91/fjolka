-- The upper size limit for releases can be set per quality profile.
--
-- quality_profiles.max_size_percent: percent of the usual upper bound for the
-- format and kind of release (100, the default and also for profiles that
-- exist already, is how it was before); 0 means no upper limit. The lower
-- bound stays as it is.
ALTER TABLE quality_profiles ADD COLUMN max_size_percent integer NOT NULL DEFAULT 100
    CHECK (max_size_percent = 0 OR max_size_percent BETWEEN 50 AND 1000);
