-- Acquisition, part 4: new releases of monitored artists, quality upgrades,
-- the release radar and the weekly discovery outside the library.

-- MusicBrainz' rating of a release group (0 to 5) and the number of votes, kept
-- from the discography browse. The weekly discovery picks the best rated album.
ALTER TABLE catalog_release_groups
    ADD COLUMN rating       real,
    ADD COLUMN rating_votes integer NOT NULL DEFAULT 0;

-- Release groups of a monitored artist seen at the last check. A dated group
-- that isn't listed is new. Groups without a date are not listed until MusicBrainz dates them.
ALTER TABLE monitored_artists
    ADD COLUMN known_groups uuid[] NOT NULL DEFAULT '{}';

-- New releases of monitored artists, recorded when the check finds them. A
-- release dated in the future is "upcoming" until its day; on that day
-- (handled_at NULL until then) it becomes wanted when the artist's monitor_new
-- is on. auto_wanted says whether it did. Title, type and date are copied and
-- updated while MusicBrainz changes them.
CREATE TABLE release_events (
    release_group_mbid uuid PRIMARY KEY,
    artist_mbid        uuid NOT NULL,
    artist_name        text NOT NULL DEFAULT '',
    title              text NOT NULL,
    primary_type       text NOT NULL DEFAULT '',
    first_release_date text NOT NULL DEFAULT '',
    detected_at        timestamptz NOT NULL DEFAULT now(),
    handled_at         timestamptz,
    auto_wanted        boolean NOT NULL DEFAULT false
);
CREATE INDEX release_events_artist_idx ON release_events (artist_mbid);
CREATE INDEX release_events_detected_idx ON release_events (detected_at DESC);

-- Upgrades. A quality profile with upgrade = true looks for a better copy of
-- albums in the library that are below its cutoff.
--
--   wanted_albums.upgrade        the album is in the library; the search is for a
--                                better copy, whose import replaces the old files
--   wanted_albums.upgrade_retry_at  after fruitless upgrade searches the album rests
--                                until then
--   wanted_albums.source         request: a person asked; new_release: a monitored
--                                artist released it; upgrade: found by the library-wide
--                                upgrade search; upgrade_manual: an admin asked for an
--                                upgrade of an album that was in the library before
ALTER TABLE quality_profiles ADD COLUMN upgrade boolean NOT NULL DEFAULT false;
ALTER TABLE wanted_albums
    ADD COLUMN source           text NOT NULL DEFAULT 'request' CHECK (source IN ('request', 'new_release', 'upgrade', 'upgrade_manual')),
    ADD COLUMN upgrade          boolean NOT NULL DEFAULT false,
    ADD COLUMN upgrade_retry_at timestamptz;

-- Release radar of one person: new releases of artists they listen to, of
-- artists in the library and of monitored artists, rebuilt in the background.
-- reason: listen, library or monitored. Status (in the library, wanted ...) is
-- worked out when the radar is read.
CREATE TABLE radar_items (
    user_id            bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    release_group_mbid uuid NOT NULL,
    artist_mbid        uuid NOT NULL,
    artist_name        text NOT NULL DEFAULT '',
    title              text NOT NULL,
    primary_type       text NOT NULL DEFAULT '',
    first_release_date text NOT NULL DEFAULT '',
    reason             text NOT NULL CHECK (reason IN ('listen', 'library', 'monitored')),
    position           smallint NOT NULL,
    PRIMARY KEY (user_id, release_group_mbid)
);

-- Weekly discovery outside the library: one album of each of several artists
-- the person doesn't have, similar to what they listen to. week is the Monday
-- of the week the list was made for; the person sees the latest week.
CREATE TABLE weekly_picks (
    user_id            bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    week               date NOT NULL,
    position           smallint NOT NULL,
    artist_mbid        uuid NOT NULL,
    artist_name        text NOT NULL,
    release_group_mbid uuid NOT NULL,
    title              text NOT NULL,
    primary_type       text NOT NULL DEFAULT '',
    first_release_date text NOT NULL DEFAULT '',
    via_name           text NOT NULL DEFAULT '',
    created_at         timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, week, position)
);
CREATE INDEX weekly_picks_artist_idx ON weekly_picks (user_id, artist_mbid);

-- When the lists of a person were made, so an empty result isn't made again every hour.
CREATE TABLE radar_state (
    user_id     bigint PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    radar_at    timestamptz,
    weekly_week date,
    weekly_at   timestamptz
);
