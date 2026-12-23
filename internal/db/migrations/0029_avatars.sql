-- A person's profile picture, always a square JPEG made by the server.
-- avatar_rev is 0 without a picture, else a value that changes with every
-- upload (epoch milliseconds), used to bust caches.
ALTER TABLE users
    ADD COLUMN avatar bytea,
    ADD COLUMN avatar_rev bigint NOT NULL DEFAULT 0;
