# Casting: Chromecast and AirPlay

The web app can play on a Chromecast or an AirPlay speaker. The cast button lists the Chromecasts the server
[finds on its network](#devices-found-by-the-server); this works in every browser. **Other device** in that
list, and AirPlay, use the browser you play from.

## AirPlay (Safari, iPhone, iPad, Mac)

Nothing to set up. When Safari finds an AirPlay device, an AirPlay icon appears in the player bar (on phones and tablets an entry in its "⋯" menu). The sound
still comes from the browser's own audio, so the queue, radio and listening history work as always.

## Chromecast through the browser: "Other device" (Chrome, Edge, Chrome on Android)

1. **Serve Fjolka over HTTPS.** Google's Cast SDK only works on secure pages. Use a reverse proxy
   (Caddy, Traefik, nginx) with a certificate, or Tailscale HTTPS. See [reverse proxy and HTTPS](admin/reverse-proxy.md).
2. **Open Fjolka through that address**, not through `localhost` or an IP address. The Chromecast fetches the
   songs itself, so it must be able to reach the server on your network.
3. **Put the Chromecast on the same Wi-Fi** as your device and tap "Devices" in the player bar (on phones and tablets in its "⋯" menu), then **Other device**.

In Chromium on an `http://` address, Settings, Playback shows a short guide for these steps.

While casting, the player bar says "Playing on <device>". Play, pause, seek, volume, next and previous work
from the web app. The queue stays in the web app and the receiver gets one song at a time, so the web page
has to stay open. When you stop casting, playback continues on the device at the same position. A song the
receiver can't load or play is tried once more as a transcode, then skipped.

### Reloading the page

The receiver keeps playing while the page reloads. The web app brings back the queue it stored in the
browser and resumes the Cast session (`resumeSavedSession`): if the receiver plays the current song or
another one of the queue, the app takes it over without loading it again; if the song ended meanwhile, the
next one starts. The device itself stays silent while the session comes back; if none does within 8 seconds,
the queue is left paused. A short network dropout only re-syncs the state; if the receiver has nothing left
and the song had time to end, the next one starts.

Only one tab drives the receiver (Web Locks, lock `fjolka.cast`). Another tab that joins the session stays
paused and leaves the receiver alone; pressing play or choosing a song there takes the receiver over, and the
first tab falls silent.

### Receiver name

Devices show "Fjolka". The application ID of Fjolka's receiver is built in, so there is nothing to set up. This
holds for casting from the browser and through the server. Song title and artist are sent too.

The ID is the constant `FjolkaAppID` in `internal/cast/media.go`. The look of the receiver comes from
`website/public/cast/receiver.css`, published at `https://jeansy91.github.io/fjolka/cast/receiver.css`. If the
constant is empty, Google's Default Media Receiver is used.

If the server casts and Fjolka's receiver does not start, it uses the Default Media Receiver instead.

For a fork with its own name:

1. Register a **Styled Media Receiver** in the
   [Google Cast SDK Developer Console](https://cast.google.com/publish). Google charges a one-time fee.
2. Tick **Supports casting to audio-only devices**, otherwise speakers and soundbars are not found.
3. Publish the receiver. Until then it works only on devices registered in the console, and browsers find only
   those.
4. Put its application ID into `FjolkaAppID` and build Fjolka.

### A device shows up twice

The list of devices you pick from belongs to the browser and Google. Fjolka neither builds that list nor can
filter it, so it cannot hide duplicate entries. The list of
[devices found by the server](#devices-found-by-the-server) has each device once.

### Privacy

Chromecast support loads Google's sender script (`gstatic.com`) in the browser, which contacts Google. The
switch **Google Cast in the browser** under Settings, Playback (per device, on by default) turns that off; then nothing is
loaded from Google. Without it, Fjolka works as before.

### Formats

The receiver plays the original file when the quality is "Original" and the format is MP3, FLAC, AAC/M4A,
Ogg or WAV. Everything else (ALAC, WMA, AIFF, ...) and every other quality is sent as MP3 at the bitrate of
the quality (at most 320 kbit/s), which needs ffmpeg on the server. Seeking in a transcoded song restarts
the stream at the new position.

### How the receiver gets the music

A Chromecast has no login. The web app asks the server for a Cast token (`POST /api/cast/session`) and gives
the receiver addresses of the form

```
https://fjolka.example/api/cast/{token}/tracks/{id}/stream?format=&bitrate=&start=
https://fjolka.example/api/cast/{token}/albums/{id}/cover
```

- The token is signed with a key derived from the server's secret key (`FJOLKA_SECRET_KEY`, or the key kept in
  the database) over the person's id and an expiry of 12 hours. Nothing is stored. The web app fetches a new
  one well before it runs out.
- It opens only these two read-only routes (the same handlers as the normal stream and cover, with Range
  support). It is not a session: it doesn't work as a cookie, in a query string or on any other route.
- Deleting the account makes its tokens useless at once. Changing `FJOLKA_SECRET_KEY` invalidates all tokens.
- The two routes answer with `Cross-Origin-Resource-Policy: cross-origin` and `Access-Control-Allow-Origin: *`,
  because the receiver is another origin. Server logs show the path without the token.
- Anybody who gets hold of an address can play that song until the token expires, so don't share
  screenshots of the receiver's debug view.

The content security policy allows scripts from `https://www.gstatic.com` and from Chrome's built-in Cast
extension for this; nothing else.

## Devices found by the server

Besides the browser route above, the Fjolka server can find and control Chromecasts itself. It then holds the
queue, so **playback goes on with the browser closed**, records the listening history and sends title, artist,
album and cover to the device. Pick a device behind the cast button in the player bar.

- **Finding devices.** When the list is asked for, the server sends one mDNS query (`_googlecast._tcp.local`) on
  every network interface and listens for about two seconds. There is no permanent traffic. A device that
  answers on several interfaces or addresses is listed once; one that stops answering drops out after a few
  minutes. Speaker groups are listed too.
- **Home network only.** The server can only reach devices in its own network. From outside (mobile data, a
  friend's Wi-Fi) you can control what plays at home, but not find devices where you are; use the browser route
  for those.
- **Who sees what.** Everybody sees and controls only their own playback. A device somebody else uses is shown
  as in use; starting on it takes it over. When another app takes a device over, Fjolka lets go of it without
  stopping that app.
- **Formats** are chosen as described under [Formats](#formats). A song the device refuses is retried once as
  MP3 and then skipped; after three failed songs in a row playback stops.
- **Volume** of the device has a slider in the Devices panel (on phones and tablets too) and in the player bar
  on wide screens. A device with a fixed volume only controls it itself.
- **Radio** is not refilled by the server: it plays the queue it was given.
- A server restart ends the playback.

### Docker

A container in Docker's default (bridge) network does not receive multicast, so the server finds no device.
The [Android app](android.md#chromecasts-on-the-phones-wi-fi) searches the phone's Wi-Fi instead: when an admin
taps a device it found, Fjolka adds it and starts casting, and everybody else sees it from then on. The server
must still be able to connect to the device. Without the app, either:

- **Enter the device in Fjolka** (as an admin) by IP address or host name. Give the device a fixed address in
  your router, or the entry goes stale. Only private network addresses are accepted. Or
- **run Fjolka with host networking** (`network_mode: host`, without `ports`). The container then no longer
  resolves `postgres`, so the database must be reachable via `localhost`: publish it with
  `ports: ["127.0.0.1:5432:5432"]` and use `@localhost:5432` in `FJOLKA_DATABASE_URL`.

### The address the device fetches from

The device loads songs and covers from the address you started the playback with (scheme from a trusted proxy's
`X-Forwarded-Proto`, host from the `Host` header, which the proxy must pass on; nginx:
`proxy_set_header Host $host;`). That address must work for the device: `localhost` and loopback addresses are
refused with the code `local_address`. If the device can't resolve or reach your address, set
`FJOLKA_CAST_URL`, e.g. `http://192.168.1.10:8090`; it is then used for everybody. With HTTPS the certificate
must be one the Chromecast trusts (a self-signed one does not work).

### API

All routes need a login.

| Endpoint | |
|----------|-|
| `GET /api/cast/devices?refresh=1` | `{"items": [{"id", "name", "model", "kind": "video"\|"audio"\|"group", "manual", "inUse", "host" (admins only)}], "discovery": "ok"\|"none"}`; `none` means the query could not be sent or nothing ever answered |
| `POST /api/cast/devices` | Admin: `{"host", "name"?, "model"?, "kind"?}` adds a device by address; `name`, `model` and `kind` (`video` or `audio`) only fill in what the device doesn't say itself |
| `DELETE /api/cast/devices/{id}` | Admin: removes a device added by address |
| `GET /api/cast/player?queue=1` | `{"session": null}` or `{"session": {"deviceId", "deviceName", "status": "connecting"\|"playing"\|"paused"\|"buffering"\|"ended"\|"error", "error", "index", "position", "duration", "volume", "muted", "volumeFixed", "queueVersion", "context", "updatedAt", "startedAt", "listenedMs"}}`; with `queue=1` also `tracks` and `keys`. `volumeFixed` is only there, as `true`, for a device that controls its volume itself; the `volume` command then does nothing |
| `PUT /api/cast/player` | `{"deviceId", "trackIds", "keys", "index", "position", "play", "quality", "context", "startedAt"?, "listenedMs"?}` starts or moves a session (at most 5000 tracks). `startedAt` and `listenedMs` continue a play that began in the browser |
| `PUT /api/cast/player/queue` | `{"trackIds", "keys", "index", "version"}` replaces the queue; the current song goes on if its key stays. 409 `stale` for an old `version` |
| `POST /api/cast/player/command` | `{"action": "play"\|"pause"\|"next"\|"previous"\|"jump"\|"seek"\|"volume"\|"stop", "value"?}`. `stop` answers `{"session": null, "last": {"trackId", "index", "position", "startedAt", "listenedMs", "playing"}}`; with `"value": 1` the client goes on with that play and the server does not record it |

The session's `error` is `connect_failed`, `launch_failed`, `playback_failed` or `connection_lost`. Errors of a
request carry a `code`, among them `too_many`, `local_address`, `device_unreachable` and `stale`.

## Home Assistant

Home Assistant can show what Fjolka plays on a Chromecast, and the songs that come next. Its own Cast
integration can't show a queue, because it reads no queue items from the device. So Home Assistant asks Fjolka
instead, with a read-only key.

Each person creates their own key under Settings, Apps, card **Home Assistant**. There is one key per person.
Creating a new one stops the old one at once. Changing the password deletes it. The key opens only the queue
route below: it is no session, it is not accepted in a query string, and it can't control anything.

| Endpoint | |
|----------|-|
| `GET /api/me/home-assistant` | Login: `{"key": null}` or `{"key": {"createdAt", "lastUsedAt"}}` |
| `POST /api/me/home-assistant` | Login: creates or replaces the key, `{"key", "secret"}`. The secret (`fjha_...`) is shown only once |
| `DELETE /api/me/home-assistant` | Login: deletes the key (204, or 404 without one) |
| `GET /api/home-assistant/queue?device=&limit=` | Needs `Authorization: Bearer <key>`, a login cookie does not work. `{"state": "playing"\|"paused"\|"buffering"\|"idle", "device", "title", "artist", "album", "index", "total", "next": [{"title", "artist", "album"}]}`. `index` counts from 1. `next` holds up to `limit` songs (1 to 50, default 20). With `device` (a device ID from `GET /api/cast/devices`) a session on another device counts as idle. All fields are always there; when idle they are empty or 0 |

Limits:

- Only playback started through Fjolka's own device list shows up, not **Other device**.
- Home Assistant must be able to reach Fjolka's address.
- There are no positions, times or covers. Home Assistant stores every change of an attribute in its database.

### Set up

In `configuration.yaml`, with your address, device ID and key. If the file already has a `rest:` line, add only the
lines below it there. Restart Home Assistant afterwards.

```yaml
rest:
  - resource: "http://192.168.1.10:8090/api/home-assistant/queue"
    params:
      device: "DEVICE_ID"
    headers:
      Authorization: "Bearer KEY"
    scan_interval: 10
    sensor:
      - name: "Fjolka Soundbar"
        unique_id: "fjolka_queue_DEVICE_ID"
        icon: mdi:playlist-music
        value_template: "{{ value_json.state }}"
        availability: "{{ value_json is defined and value_json.state is defined }}"
        json_attributes:
          - device
          - title
          - artist
          - album
          - index
          - total
          - next
```

A card for the dashboard:

```yaml
type: markdown
title: Soundbar
content: |
  {% set s = 'sensor.fjolka_soundbar' %}
  {% if states(s) in ['playing', 'paused', 'buffering'] %}
  **{{ state_attr(s, 'title') }}**
  {{ state_attr(s, 'artist') }}

  {% for t in state_attr(s, 'next') or [] %}
  {{ loop.index }}. {{ t.title }} · {{ t.artist }}
  {% endfor %}
  {% else %}
  Nothing is playing.
  {% endif %}
```
