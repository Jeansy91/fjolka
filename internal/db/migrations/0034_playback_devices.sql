-- Playback on several devices of one person: every browser is a "device" that
-- reports what it plays, so the other browsers of the same profile can show
-- it, control it and take it over.
--
-- playback_devices: the last playback state of one browser. device_id is
-- chosen by the browser and only unique per person.
--
--   name            automatic label, e.g. "Edge · Android"
--   custom_name     set by the person; wins over name
--   tab             which tab of that browser owns the state
--   queue           queue of the web player, a JSON object the server does not
--   progress        interpret; the same for the progress
--   track_id        current song; null if there is none or it left the library
--   updated_at      last change of the state (also plain progress); the
--                   position of a playing device is counted on from here
--   last_seen       last time the browser connected or sent anything
CREATE TABLE playback_devices (
    user_id      bigint      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    device_id    text        NOT NULL,
    name         text        NOT NULL,
    custom_name  text,
    kind         text        NOT NULL CHECK (kind IN ('phone', 'tablet', 'desktop')),
    tab          text        NOT NULL DEFAULT '',
    queue        jsonb,
    progress     jsonb,
    track_id     bigint      REFERENCES tracks (id) ON DELETE SET NULL,
    playing      boolean     NOT NULL DEFAULT false,
    position_ms  bigint      NOT NULL DEFAULT 0,
    queue_length int         NOT NULL DEFAULT 0,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    last_seen    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, device_id)
);
CREATE INDEX playback_devices_track_idx ON playback_devices (track_id);
