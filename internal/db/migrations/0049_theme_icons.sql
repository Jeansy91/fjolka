-- Icons of theme playlists.
--
-- theme_playlists.icon is the icon a person picked for their own theme, by
-- name. NULL means the icon that fits the theme, chosen by the server.

ALTER TABLE theme_playlists ADD COLUMN icon text;
