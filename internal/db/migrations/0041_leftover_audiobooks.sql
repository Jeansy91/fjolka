-- Leftovers matched to an audiobook or audio drama get a verdict of their own:
-- they are not sorted into the music library.
ALTER TABLE leftover_items DROP CONSTRAINT leftover_items_verdict_check;
ALTER TABLE leftover_items ADD CONSTRAINT leftover_items_verdict_check
    CHECK (verdict IN ('', 'fits', 'better', 'duplicate', 'unsure', 'unknown', 'in_use', 'audiobook'));
