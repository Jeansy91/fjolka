-- Acquisition, part 2: search releases through Prowlarr, send them to download
-- clients, follow the downloads. Importing the finished files comes later.
--
-- Secrets (API keys, passwords) are encrypted with the server's secret key
-- (the one for app passwords); the key's id is stored next to each value so
-- a key change can be detected and the values re-encrypted. They are never
-- sent to the web app.

-- Prowlarr is the only indexer source: it aggregates Torznab and Newznab
-- indexers. One row, id = 1.
CREATE TABLE prowlarr_config (
    id          smallint PRIMARY KEY CHECK (id = 1),
    url         text NOT NULL DEFAULT '',
    api_key_enc bytea,
    key_id      text NOT NULL DEFAULT '',
    enabled     boolean NOT NULL DEFAULT true,
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- Download clients. A release goes to the first enabled client for its
-- protocol (qbittorrent: torrent, sabnzbd: usenet) by priority, lowest first.
--
--   username    qBittorrent user name (unused for SABnzbd)
--   secret_enc  password (qBittorrent) or API key (SABnzbd)
--   category    the category releases are added with; downloads are found by it
--   save_path   optional download folder passed to qBittorrent
CREATE TABLE download_clients (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind       text NOT NULL CHECK (kind IN ('qbittorrent', 'sabnzbd')),
    name       text NOT NULL,
    url        text NOT NULL,
    username   text NOT NULL DEFAULT '',
    secret_enc bytea,
    key_id     text NOT NULL DEFAULT '',
    category   text NOT NULL DEFAULT 'fjolka',
    save_path  text NOT NULL DEFAULT '',
    enabled    boolean NOT NULL DEFAULT true,
    priority   integer NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX download_clients_name_idx ON download_clients (lower(name));

-- Quality profiles.
--
--   formats          allowed formats, best first (codes like flac24, flac, mp3_320)
--   cutoff           format that is good enough; better ones don't score higher for it
--   min_seeders      torrents with fewer seeders are rejected
--   preferred_words  words in the release title that raise the score
--   ignored_words    words that reject a release
--   is_default       at most one profile
CREATE TABLE quality_profiles (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name            text NOT NULL,
    formats         text[] NOT NULL,
    cutoff          text NOT NULL DEFAULT '',
    min_seeders     integer NOT NULL DEFAULT 1 CHECK (min_seeders >= 0),
    preferred_words text[] NOT NULL DEFAULT '{}',
    ignored_words   text[] NOT NULL DEFAULT '{}',
    is_default      boolean NOT NULL DEFAULT false,
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX quality_profiles_name_idx ON quality_profiles (lower(name));
CREATE UNIQUE INDEX quality_profiles_default_idx ON quality_profiles (is_default) WHERE is_default;

INSERT INTO quality_profiles (name, formats, cutoff, min_seeders, ignored_words, is_default) VALUES
    ('Verlustfrei bevorzugt', ARRAY['flac24', 'flac', 'alac', 'mp3_320', 'mp3_v0'], 'flac', 1, ARRAY['upsampled', 'mqa'], true),
    ('Nur verlustfrei',       ARRAY['flac24', 'flac', 'alac'],                      'flac', 1, ARRAY['upsampled', 'mqa'], false);

-- wanted_albums learns about searching.
--
--   quality_profile_id  NULL = the default profile
--   status_detail      why the album waits or failed (a code the web app translates):
--                      no_results, only_rejected, search_error, not_configured,
--                      download_failed, cancelled
--   search_attempts    searches without a download since the last success
--   next_search_at     NULL = search as soon as possible
ALTER TABLE wanted_albums
    ADD COLUMN quality_profile_id bigint REFERENCES quality_profiles (id) ON DELETE SET NULL,
    ADD COLUMN status_detail      text NOT NULL DEFAULT '',
    ADD COLUMN search_attempts    integer NOT NULL DEFAULT 0,
    ADD COLUMN last_searched_at   timestamptz,
    ADD COLUMN next_search_at     timestamptz;

-- Releases sent to download clients. A failed row doubles as the blocklist:
-- the same release is not tried again for the album.
--
--   guid, indexer_id  identify the release at Prowlarr
--   client_ref        torrent hash (lower case) or SABnzbd nzo_id; empty until known
--   status   queued       sent to the client, not started
--            downloading  in progress
--            completed    finished, waiting for the import
--            failed       the client failed, the release vanished, or an admin cancelled it
--            imported     the files are in the library
--   progress 0 to 1
--   client_path  where the client keeps the finished download (as the client sees it)
CREATE TABLE downloads (
    id                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    release_group_mbid uuid NOT NULL REFERENCES wanted_albums (release_group_mbid) ON DELETE CASCADE,
    title              text NOT NULL,
    guid               text NOT NULL,
    indexer_id         integer NOT NULL DEFAULT 0,
    indexer            text NOT NULL DEFAULT '',
    protocol           text NOT NULL CHECK (protocol IN ('torrent', 'usenet')),
    format             text NOT NULL DEFAULT '',
    score              integer NOT NULL DEFAULT 0,
    size               bigint NOT NULL DEFAULT 0,
    client_id          bigint REFERENCES download_clients (id) ON DELETE SET NULL,
    client_name        text NOT NULL DEFAULT '',
    client_ref         text NOT NULL DEFAULT '',
    status             text NOT NULL DEFAULT 'queued'
                       CHECK (status IN ('queued', 'downloading', 'completed', 'failed', 'imported')),
    progress           real NOT NULL DEFAULT 0,
    speed              bigint NOT NULL DEFAULT 0,
    eta                integer NOT NULL DEFAULT -1,
    error              text NOT NULL DEFAULT '',
    client_path        text NOT NULL DEFAULT '',
    manual             boolean NOT NULL DEFAULT false,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    completed_at       timestamptz
);
CREATE INDEX downloads_album_idx ON downloads (release_group_mbid, created_at DESC);
CREATE INDEX downloads_status_idx ON downloads (status) WHERE status IN ('queued', 'downloading');
-- One live download per album.
CREATE UNIQUE INDEX downloads_active_idx ON downloads (release_group_mbid) WHERE status IN ('queued', 'downloading', 'completed');
