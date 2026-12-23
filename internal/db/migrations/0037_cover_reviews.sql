-- Import history: admins go through the covers of freshly imported albums and
-- tick them off. The history itself is derived from downloads, leftover_items
-- and albums; only the ticks are stored.
--
-- cover_reviews has one row per album that was ticked off:
--
--   art_rev      the albums.art_rev the admin saw; a changed cover opens the
--                album again
--   reviewed_at  when it was ticked; a newer import opens the album again
--   reviewed_by  who ticked it; NULL after the account was deleted
CREATE TABLE cover_reviews (
    album_id    bigint PRIMARY KEY REFERENCES albums (id) ON DELETE CASCADE,
    art_rev     int NOT NULL,
    reviewed_at timestamptz NOT NULL DEFAULT now(),
    reviewed_by bigint REFERENCES users (id) ON DELETE SET NULL
);
