-- Playlist import: take over a playlist from Spotify, Deezer or YouTube Music
-- (or a CSV export) as a Fjolka playlist, load the albums the library lacks
-- and put the missing songs in place once they arrive.
--
-- playlist_imports: one row per imported list: a playlist, the favorites of a
-- service (which become Fjolka likes), or both. The playlist and the person
-- own it: deleting either deletes the import (the source list is only a
-- remembered copy). The provider ids are those of the Go registry (spotify,
-- deezer, ytmusic, file; later more).
--
--   playlist_id    the Fjolka playlist; null for an import that only likes songs
--   like_songs     songs that are matched (now or when their album arrives) are
--                  liked for the person; never unliked again
--   favorites      the source is the person's favorites at the service (Liked
--                  Songs, Deezer favorites, liked music of YouTube Music); only
--                  for the display, the person may correct it
--
--   external_ref   what the provider needs to read the list again (a playlist
--                  id; empty for files, which can't be read again)
--   sync           re-read the source daily and append new songs
--   sync_requested "match now" was asked for; the background job clears it
--   fetch_missing  load albums of missing songs automatically; only has an
--                  effect for people without request limits and with downloads
--                  set up (see acquisition, same rule as the discovery fetch)
--   truncated      the provider returned only a part of a long list
--   last_checked_at  last attempt to re-read the source; a failed attempt
--                  sets it back so the next one comes sooner
--   last_error     short code of the last failure of reading the source
CREATE TABLE playlist_imports (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id         bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    playlist_id     bigint UNIQUE REFERENCES playlists (id) ON DELETE CASCADE,
    like_songs      boolean NOT NULL DEFAULT false,
    favorites       boolean NOT NULL DEFAULT false,
    provider        text NOT NULL,
    external_ref    text NOT NULL DEFAULT '',
    source_url      text NOT NULL DEFAULT '',
    source_name     text NOT NULL DEFAULT '',
    image_url       text NOT NULL DEFAULT '',
    sync            boolean NOT NULL DEFAULT false,
    sync_requested  boolean NOT NULL DEFAULT false,
    fetch_missing   boolean NOT NULL DEFAULT true,
    truncated       boolean NOT NULL DEFAULT false,
    created_at      timestamptz NOT NULL DEFAULT now(),
    last_synced_at  timestamptz,
    last_checked_at timestamptz,
    last_error      text NOT NULL DEFAULT '',
    CHECK (playlist_id IS NOT NULL OR like_songs)
);
CREATE INDEX playlist_imports_user_idx ON playlist_imports (user_id);
CREATE INDEX playlist_imports_sync_idx ON playlist_imports (last_checked_at) WHERE sync OR sync_requested;

-- playlist_import_tracks: the source list, in the order of the source. The
-- position is the place in the source (0-based, new songs of a sync get the
-- next ones), not in the Fjolka playlist.
--
--   status  unresolved only the video id is known (YouTube Takeout); the
--                      background job looks the title up, then it is pending
--           pending    not looked up yet (the background job does that; a
--                      restart just carries on)
--           matched    a song of the library (song_id)
--           missing    not in the library; MusicBrainz knows the album
--                      (release_group_mbid, rg_*), nothing was asked for yet
--           queued     the album is wanted (loaded automatically, or somebody
--                      wished for it); the song comes when it is imported
--           not_found  neither in the library nor on MusicBrainz
--           removed    the person took the song out of the playlist
--   inserted  the matched song is in the Fjolka playlist; false = still to be
--             put in its place. Every row is inserted once, so a song the
--             person removed by hand is not added again.
--   added_at  when the person added the song at the source (if it tells);
--             the date of the like
--   liked     the like was made (once; a song the person unlikes is not liked again)
--   attempts  failed MusicBrainz (or title) lookups; after 3 the row is not_found
CREATE TABLE playlist_import_tracks (
    import_id          bigint NOT NULL REFERENCES playlist_imports (id) ON DELETE CASCADE,
    position           int NOT NULL,
    title              text NOT NULL,
    artists            text[] NOT NULL DEFAULT '{}',
    album              text NOT NULL DEFAULT '',
    isrc               text NOT NULL DEFAULT '',
    duration_ms        int NOT NULL DEFAULT 0,
    explicit           boolean NOT NULL DEFAULT false,
    external_id        text NOT NULL DEFAULT '',
    status             text NOT NULL DEFAULT 'pending'
                       CHECK (status IN ('unresolved', 'pending', 'matched', 'missing', 'queued', 'not_found', 'removed')),
    song_id            bigint REFERENCES tracks (id) ON DELETE SET NULL,
    recording_mbid     uuid,
    release_group_mbid uuid,
    rg_title           text NOT NULL DEFAULT '',
    rg_artist          text NOT NULL DEFAULT '',
    rg_artist_mbid     uuid,
    rg_type            text NOT NULL DEFAULT '',
    rg_date            text NOT NULL DEFAULT '',
    inserted           boolean NOT NULL DEFAULT false,
    added_at           timestamptz,
    liked              boolean NOT NULL DEFAULT false,
    inserted_at        timestamptz,
    attempts           smallint NOT NULL DEFAULT 0,
    PRIMARY KEY (import_id, position)
);
CREATE INDEX playlist_import_tracks_status_idx ON playlist_import_tracks (status) WHERE status <> 'matched';
CREATE INDEX playlist_import_tracks_like_idx ON playlist_import_tracks (import_id) WHERE status = 'matched' AND NOT liked;
CREATE INDEX playlist_import_tracks_group_idx ON playlist_import_tracks (release_group_mbid) WHERE release_group_mbid IS NOT NULL;

-- Answers of MusicBrainz to the lookups of imports, so the same song (on
-- another list, or a list read again) costs no request: key is "isrc:..." or
-- "rec:<artist>|<title>" in folded form, result the compact list of
-- recordings with their best album. Empty answers are kept as well, for a
-- shorter time (the code decides).
CREATE TABLE playlist_import_lookups (
    key        text PRIMARY KEY,
    result     jsonb NOT NULL,
    fetched_at timestamptz NOT NULL DEFAULT now()
);

-- Albums loaded for a playlist import have the source 'playlist': added from
-- an import of the person in requested_by, with no request row (so no quota,
-- no approval; only for people without request limits).
ALTER TABLE wanted_albums DROP CONSTRAINT wanted_albums_source_check;
ALTER TABLE wanted_albums
    ADD CONSTRAINT wanted_albums_source_check CHECK (source IN ('request', 'new_release', 'upgrade', 'upgrade_manual', 'discovery', 'playlist'));

-- Spotify accounts: every person brings their own Spotify developer app
-- (the Client ID is no secret; the flow is Authorization Code with PKCE, so
-- there is no client secret) and connects their own account to it. That lets
-- the Web API read their private playlists and Liked Songs in full.
--
--   spotify_apps          the person's app: Client ID and an optional
--                         redirect address (empty = http://127.0.0.1:8888/callback)
--   spotify_accounts      the connection. Tokens are sealed with the server
--                         key (see auth.Keys); key_id names the key. The
--                         client_id is the one the tokens were issued for
--                         (a refresh needs it, even after the app was changed).
--   spotify_auth_states   a started connection: the random state, the PKCE
--                         verifier and the redirect address used, bound to the
--                         person, valid for a short time and usable once.
CREATE TABLE spotify_apps (
    user_id      bigint PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    client_id    text NOT NULL,
    redirect_uri text NOT NULL DEFAULT '',
    updated_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE spotify_accounts (
    user_id           bigint PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    spotify_user_id   text NOT NULL,
    display_name      text NOT NULL DEFAULT '',
    client_id         text NOT NULL,
    refresh_token_enc bytea NOT NULL,
    access_token_enc  bytea,
    key_id            text NOT NULL,
    expires_at        timestamptz,
    scopes            text NOT NULL DEFAULT '',
    connected_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE spotify_auth_states (
    state        text PRIMARY KEY,
    user_id      bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    client_id    text NOT NULL,
    verifier     text NOT NULL,
    redirect_uri text NOT NULL,
    expires_at   timestamptz NOT NULL
);
CREATE INDEX spotify_auth_states_user_idx ON spotify_auth_states (user_id);

-- The profile a person gave for a service that needs no login (Deezer: the
-- link of the public profile). ref is what the provider reads (the user id).
CREATE TABLE import_profiles (
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider   text NOT NULL,
    ref        text NOT NULL,
    name       text NOT NULL DEFAULT '',
    image_url  text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, provider)
);

-- The last archive a person uploaded for a service (YouTube Music: the Google
-- Takeout), read into sources: lists of songs, with the video ids only. The
-- person picks from it and the picks are imported from here; a newer upload
-- replaces it. Old ones are deleted after 30 days.
CREATE TABLE import_archives (
    user_id     bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider    text NOT NULL,
    uploaded_at timestamptz NOT NULL DEFAULT now(),
    data        jsonb NOT NULL,
    PRIMARY KEY (user_id, provider)
);

-- Titles of YouTube videos that were looked up (InnerTube), so a video on
-- several lists costs one request. found false: YouTube doesn't know it any more.
CREATE TABLE ytmusic_videos (
    video_id    text PRIMARY KEY,
    found       boolean NOT NULL,
    title       text NOT NULL DEFAULT '',
    artists     text[] NOT NULL DEFAULT '{}',
    album       text NOT NULL DEFAULT '',
    duration_ms int NOT NULL DEFAULT 0,
    fetched_at  timestamptz NOT NULL DEFAULT now()
);
