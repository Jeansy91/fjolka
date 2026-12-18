-- Explicit editions are preferred over clean, edited or censored ones.
--
-- quality_profiles.prefer_explicit: when on (the default, also for profiles
-- that exist already), search results marked clean/edited/censored rank below
-- every other result, explicit ones slightly above equal ones, and a clean
-- album in the library may be upgraded to its explicit edition.
ALTER TABLE quality_profiles ADD COLUMN prefer_explicit boolean NOT NULL DEFAULT true;
