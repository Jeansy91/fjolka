-- Removing wishes. A person can take any of their wishes off the list, an
-- admin any wish. Pending and cancelled wishes are deleted for good. Decided
-- ones (approved, rejected) are only hidden: they stay in the table with
-- removed_at set, because they count against the weekly quota for seven days
-- and deleting them would let people ask for more than their quota allows.
-- Hidden rows are deleted for good once they are older than the quota window.
ALTER TABLE requests ADD COLUMN removed_at timestamptz;
