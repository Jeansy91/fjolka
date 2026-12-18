# Casting: Chromecast and AirPlay

The web app can play on a Chromecast or an AirPlay speaker. Both are on the device you play from; nothing
is set up on the server beyond HTTPS for Chromecast.

## AirPlay (Safari, iPhone, iPad, Mac)

Nothing to set up. When Safari finds an AirPlay device, an AirPlay icon appears in the player bar. The sound
still comes from the browser's own audio, so the queue, radio and listening history work as always.

## Chromecast (Chrome, Edge, Chrome on Android)

1. **Serve Fjolka over HTTPS.** Google's Cast SDK only works on secure pages. Use a reverse proxy
   (Caddy, Traefik, nginx) with a certificate, or Tailscale HTTPS. See "Exposing Fjolka" in the README.
2. **Open Fjolka through that address**, not through `localhost` or an IP address. The Chromecast fetches the
   songs itself, so it must be able to reach the server on your network.
3. **Put the Chromecast on the same Wi-Fi** as your device and tap the cast icon in the player bar.

In Chromium on an `http://` address, Settings, Playback shows a short guide for these steps.

While casting, the player bar says "Playing on <device>". Play, pause, seek, volume, next and previous work
from the web app. The queue stays in the web app and the receiver gets one song at a time, so the web page
has to stay open. When you stop casting, playback continues on the device at the same position.

### Privacy

Chromecast support loads Google's sender script (`gstatic.com`) in the browser, which contacts Google. The
switch **Chromecast** under Settings, Playback (per device, on by default) turns that off; then nothing is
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
