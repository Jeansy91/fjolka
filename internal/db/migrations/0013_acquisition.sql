-- Acquisition, part 1: requests ("wishes"), monitored artists and wanted
-- albums. Nothing is downloaded yet; later migrations add quality profiles,
-- search results and download state to wanted_albums.
--
-- Everything is keyed by MusicBrainz IDs, because the things people ask for
-- are by definition not in the library (so there is no artists/albums row).

-- Per-person overrides of the request rules (server settings
-- requests.approval and requests.weekly_quota are the defaults). NULL means
-- "use the default". Admins are always approved and have no quota.
--
--   request_approval      'always' = requests wait for an admin,
--                         'never'  = requests are approved right away
--   request_weekly_quota  0 = unlimited, N = N requests per 7 days
ALTER TABLE users
    ADD COLUMN request_approval text CHECK (request_approval IN ('always', 'never')),
    ADD COLUMN request_weekly_quota integer CHECK (request_weekly_quota BETWEEN 0 AND 1000);

-- Cache of MusicBrainz artists and release groups that may not be in the
-- library: search results and artist discographies, so a page view doesn't
-- cost MusicBrainz requests (1 per second on the public server).
--
--   discography_fetched_at  when the release groups of the artist were last
--                           browsed; NULL = never. Refreshed after ~7 days.
CREATE TABLE catalog_artists (
    mbid                   uuid PRIMARY KEY,
    name                   text NOT NULL,
    sort_name              text NOT NULL DEFAULT '',
    disambiguation         text NOT NULL DEFAULT '',
    type                   text NOT NULL DEFAULT '',
    fetched_at             timestamptz NOT NULL DEFAULT now(),
    discography_fetched_at timestamptz
);

--   artist_mbids       every artist of the credit (a discography lists the
--                      groups that contain its artist)
--   artist_name        the credit as MusicBrainz shows it ("Jay-Z & Kanye West")
--   primary_type       Album, EP, Single, Broadcast, Other (or '')
--   secondary_types    Compilation, Live, Soundtrack, Remix, ...
--   first_release_date partial dates are kept as is: "1997", "1997-05", "1997-05-21"
CREATE TABLE catalog_release_groups (
    mbid               uuid PRIMARY KEY,
    title              text NOT NULL,
    artist_mbids       uuid[] NOT NULL DEFAULT '{}',
    artist_name        text NOT NULL DEFAULT '',
    primary_type       text NOT NULL DEFAULT '',
    secondary_types    text[] NOT NULL DEFAULT '{}',
    first_release_date text NOT NULL DEFAULT '',
    fetched_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX catalog_release_groups_artist_idx ON catalog_release_groups USING gin (artist_mbids);

-- Artists whose new releases Fjolka watches (the release radar comes later).
-- One row per artist for the whole server; approved artist requests and
-- admins add them.
CREATE TABLE monitored_artists (
    artist_mbid     uuid PRIMARY KEY,
    name            text NOT NULL,
    monitor_new     boolean NOT NULL DEFAULT true,
    added_by        bigint REFERENCES users (id) ON DELETE SET NULL,
    added_at        timestamptz NOT NULL DEFAULT now(),
    last_checked_at timestamptz
);

-- Albums (release groups) Fjolka should get. Approved album requests and
-- admins add them.
--
--   status  wanted       waiting to be searched (the only one used so far)
--           searching    a search for releases is running
--           downloading  a release was sent to a download client
--           imported     the files are in the library
--           failed       nothing usable was found or the download failed
--
-- Later milestones add the quality profile, the chosen release and the
-- download reference as new columns.
CREATE TABLE wanted_albums (
    release_group_mbid uuid PRIMARY KEY,
    title              text NOT NULL,
    artist_mbid        uuid,
    artist_name        text NOT NULL DEFAULT '',
    primary_type       text NOT NULL DEFAULT '',
    first_release_date text NOT NULL DEFAULT '',
    status             text NOT NULL DEFAULT 'wanted'
                       CHECK (status IN ('wanted', 'searching', 'downloading', 'imported', 'failed')),
    requested_by       bigint REFERENCES users (id) ON DELETE SET NULL,
    added_at           timestamptz NOT NULL DEFAULT now(),
    status_changed_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX wanted_albums_status_idx ON wanted_albums (status, added_at DESC);
CREATE INDEX wanted_albums_artist_idx ON wanted_albums (artist_mbid) WHERE artist_mbid IS NOT NULL;

-- What people ask for. title and artist_name are copied, so the list reads
-- right even when the catalog cache changes.
--
--   kind    album   release_group_mbid is set (artist_mbid when known)
--           artist  artist_mbid is set
--   status  pending    waits for an admin
--           approved   done: the album is wanted, or the artist is monitored
--           rejected   an admin said no (note may say why)
--           cancelled  the person took it back while it was pending
--
-- Requests of admins, and of everybody when approval is off, are approved
-- right away. A deleted person's requests are deleted with them.
CREATE TABLE requests (
    id                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id            bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind               text NOT NULL CHECK (kind IN ('album', 'artist')),
    release_group_mbid uuid,
    artist_mbid        uuid,
    title              text NOT NULL,
    artist_name        text NOT NULL DEFAULT '',
    status             text NOT NULL DEFAULT 'pending'
                       CHECK (status IN ('pending', 'approved', 'rejected', 'cancelled')),
    decided_by         bigint REFERENCES users (id) ON DELETE SET NULL,
    decided_at         timestamptz,
    note               text NOT NULL DEFAULT '',
    created_at         timestamptz NOT NULL DEFAULT now(),
    CHECK ((kind = 'album' AND release_group_mbid IS NOT NULL) OR (kind = 'artist' AND artist_mbid IS NOT NULL))
);
CREATE INDEX requests_user_idx ON requests (user_id, created_at DESC, id DESC);
CREATE INDEX requests_status_idx ON requests (status, created_at DESC, id DESC);
-- One open request per thing, whoever asked.
CREATE UNIQUE INDEX requests_pending_album_idx ON requests (release_group_mbid) WHERE kind = 'album' AND status = 'pending';
CREATE UNIQUE INDEX requests_pending_artist_idx ON requests (artist_mbid) WHERE kind = 'artist' AND status = 'pending';
