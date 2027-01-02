# Android app

Status: **prototype**. The code is in [`android/`](../android).

The app is the web app in a WebView plus a native player. The WebView loads the web app from your own Fjolka server, so the interface is always the one of the server and there is nothing to keep in step. The songs do not play in the page but in a native [Media3](https://developer.android.com/media/media3) player that runs in a foreground service. That is what a web page cannot do on a phone:

- playback goes on with the screen off and after the app was swiped away,
- lock screen, notification, headset and Bluetooth buttons,
- **Android Auto**: mixes, themes, radios, playlists, albums and search on the car's display, without the phone's screen,
- [finding Chromecasts](#chromecasts-on-the-phones-wi-fi) on the phone's Wi-Fi when the server can't.

```
 ┌───────────────────────── Android app ─────────────────────────┐
 │  WebActivity                       PlaybackService            │
 │  ┌──────────────────┐   bridge   ┌──────────────────────────┐ │
 │  │ WebView          │◀──────────▶│ PlayerController         │ │
 │  │ web app (server) │   (JSON)   │  queue, play reports,    │ │
 │  │ player.svelte.ts │            │  radio refill, ExoPlayer │ │
 │  │  NativeOutput    │            ├──────────────────────────┤ │
 │  └──────────────────┘            │ MediaLibrarySession      │◀── Android Auto, lock screen
 │                                  │  browse tree, search     │ │
 │                                  └──────────────────────────┘ │
 └──────────────────────────────┬────────────────────────────────┘
                                ▼ session cookie of the WebView
                          Fjolka server
```

## Trying it

1. **Server:** it has to run a Fjolka version with this bridge (with an older one the app works like a browser and the music stops with the screen).
2. **App:** open Fjolka in the phone's browser and download the app your server offers (the hint on Android, later Settings, Apps, "Download"), then open the file. Android asks once whether the browser may install apps. This is the signed app built with the server image, see [Updates](#updates). The APK attached to a [release](https://github.com/Jeansy91/fjolka/releases/latest) is the same kind of build. For development, take `fjolka-android-debug` from the summary page of a CI run or build it (see [Building](#building)); a debug build gets no updates.
3. Open Fjolka, enter the server's address (`192.168.1.10:8090` or `https://music.example.org`) and sign in as usual. To change the address later, press the app icon for a moment and choose "Change server".

**Android Auto** hides apps that don't come from the Play Store until you allow them:

1. On the phone open Settings, search for "Android Auto" and open it.
2. Scroll to the bottom, tap "Version" (then "Version and permission info") ten times and confirm the developer settings.
3. Menu (three dots), "Developer settings", switch on "Unknown sources".
4. Connect the car. Fjolka is in the app list; if not, check "Customize launcher" in the Android Auto settings.

On the road the phone needs to reach the server from outside: HTTPS behind a reverse proxy, or a VPN such as WireGuard. In a home-only setup the app only works at home.

## Who is in charge

The **native player owns the queue**: it advances by itself, so it does not need the page, which Android may throttle or throw away. The page mirrors it, like it mirrors a Chromecast session of the server, and sends what the listener does.

- The page sends a window of at most 1000 songs of its queue (from at most 100 songs before the current one).
- **Plays are reported by whoever causes the change of song.** The page reports when it picks another song or replaces the queue (it knows from the state how much was heard). The app reports when it moves on by itself, or because of the lock screen, a headset or the car. The app never reports because of a message from the page.
- A radio is refilled by the page when 5 songs are left. The app does it when 2 are left, which only happens without a page.

## The bridge

The app adds `window.fjolkaNative` to pages of the configured server's origin only, main frame only (`WebViewCompat.addWebMessageListener`). Both sides send JSON strings: the page with `fjolkaNative.postMessage(text)`, the app's messages arrive in `fjolkaNative.onmessage` as `event.data`. Without the object (any browser) the web app plays with its own audio element. Unknown types and fields are ignored on both sides. All times are seconds unless the name ends in `Ms`.

The app also adds `FjolkaApp/0.1 Model/<model>` (percent-encoded) to the WebView's user agent. The page names the device after the model.

`track` below is the track JSON of the server's API. `keys` are positive integers that identify a queue entry (a song can be in it twice).

### Page to app

`queue`, `jump`, `play`, `pause`, `seek` and `stop` carry `seq`, an integer that grows with each of them and starts at 1 on each page load.

| `type` | Fields | Meaning |
|---|---|---|
| `hello` | `v: 1`, `userId`, `quality`, `transcode`, `range` | Someone is signed in. Resets the acknowledged `seq` to 0. A queue of another user is dropped. The app answers with a `state` that contains `queue` if it has one. `quality` is the quality setting (`original`, `max`, `high`, `normal`, `low`), `transcode` says whether the server has ffmpeg, `range` is the discovery range for radios. |
| `settings` | `quality`, `transcode`, `range` | One of them changed; counts from the next song that loads. |
| `queue` | `seq`, `tracks`, `keys`, `index`, `context`, `radio`, `original`, and to start: `position`, `play`, `startedAt`, `listenedMs` | The queue. With `position`: start the song at `index` there, playing or paused; `startedAt` and `listenedMs` are its play report so far. Without: an edit; the current song (`keys[index]`) goes on without interruption. `radio` is `{kind, id, label}` or null. `original` is null, or, while the queue is shuffled, its `keys` in the order to go back to. |
| `jump` | `seq`, `key`, `position`, `play`, `startedAt`, `listenedMs` | Go to another song of the queue the app has. |
| `play`, `pause` | `seq` | |
| `seek` | `seq`, `position` | |
| `volume` | `volume` | 0 to 1, on top of the device's volume. |
| `stop` | `seq`, `forget` | Stop and drop the queue without a report (the page has reported or handed the play on). `forget`: signed out, also delete what is stored. |
| `car` | `autoplay` | Whether music starts by itself when the phone connects to Android Auto. The app stores it. |
| `app` | `autoUpdate` | Only for [older apps](#updates): whether the app updates by itself. |
| `update` | `action` | `allow`: open Android's setting that lets Fjolka install apps. `check`: look for a new version now. `install`: the listener tapped "Install now": download the newer version if need be and install it; Android asks, and playback stops with it. Without the permission to install apps it opens the setting, like `allow`. |
| `sync` | | Send a `state` with `queue`. |
| `rated` | `id`, `liked`, `disliked` | The page has liked or disliked the song `id`, or taken that back (never both true). The app updates its entries and buttons; it sends no request and skips nothing. The page sends `sync` shortly after, to know what the app holds. |
| `download` | `kind`, `id`, `on` | Keep a collection on the phone, or delete it. `kind`: `album`, `playlist`, `liked` (`id` 0), `mix`, `theme`. |
| `downloads` | `action` | `refresh`: compare with the server now. `retry`: try failed songs again. `clear`: delete all downloads of this person. `clearOthers`: delete those of other people and servers. |
| `downloadSettings` | `quality?`, `wifiOnly?`, `offline?` | Change what is given. `quality` as in `hello`; `offline` is the "Offline mode" switch. |
| `cache` | `limit?`, `mobile?`, `playlists?`, `action?` | The song cache. `limit`: bytes, 0 switches it off. `mobile`: load more of the next songs on mobile data too. `playlists`: load songs of recently played playlists. `action`: `clear` empties it. |
| `report` | `body` | A play report (body of `POST /api/plays`) the page couldn't send. The app sends it later. |
| `check` | | A request of the page got no answer: look whether the server is there. |
| `castSearch` | | [Look for Chromecasts](#chromecasts-on-the-phones-wi-fi). Only sent to an app whose `app` message has `castSearch`. During a running search the app just answers with what it has. |
| `outputPicker` | | Open Android's [output switcher](#bluetooth-devices). |
| `theme` | `background`, `dark`, `name?` | Colour (`#rrggbb`) behind the system bars, and whether it is dark. `name`: the colour theme (`nordlicht`, `glut`, `fjord`) for the launcher icon; older servers don't send it. |

### App to page

| `type` | Fields | Meaning |
|---|---|---|
| `state` | `ack`, `key`, `index`, `position`, `duration`, `playing`, `buffering`, `startedAt`, `listenedMs`, `queue?`, `carAutoplay?` | Sent on every change, as the answer to `hello` and `sync`, and twice a second while the app is visible and plays. `ack` is the last `seq` handled. `key` is null without a queue. `playing` is the intent (true while buffering). `carAutoplay` is only in the answer to `hello`. `queue` is `{tracks, keys, context, radio, original}`; it is only there in answers to `hello` and `sync` and when something other than the page changed the queue (the car, a radio refill, the shuffle button). |
| `app` | `version`, `updates`, `castSearch`, `allowed`, `status`, `newVersion?`, `progress?` | About the app itself: after `hello` and on every change. `updates: "tap"`: the app installs only when asked to; [older apps](#updates) send `autoUpdate` instead. `castSearch: true`: the app answers `castSearch`; older apps don't send it. `allowed`: Android lets Fjolka install apps. `status`: `off` (a debug build, or the server has no app), `current`, `checking`, `downloading`, `ready` (`newVersion` is there to be installed; `install` downloads it first if need be), `failed` (with `newVersion` the download or installation of it, without it the check). `progress` (`loaded`, `size`, in bytes) comes only while `downloading`, at most every half second. |
| `castDevices` | `devices`, `done` | The answer to `castSearch`: all Chromecasts found so far, as `{id, name, model, kind, host}`, sent as they appear and once more with `done: true` when the search is over. `id` and `kind` are as in `GET /api/cast/devices`, `host` is a private IPv4 address. |
| `audioOutputs` | `bluetooth` | The connected [Bluetooth audio devices](#bluetooth-devices), as `[{name, active}]`: after `hello` and on every change while the app is visible. The list may be empty. `name` is "" when unknown. `active`: the phone's sound goes there; false before Android 13. An older app never sends it, and the page then shows no Bluetooth section. |
| `downloads` | `items`, `quality`, `wifiOnly`, `forced`, `offline`, `status`, `reason`, `bytes`, `free`, `others` | After `hello` and on changes, at most once a second. Without it (an older app) the page offers no downloads. `items`: `{kind, id, title, subtitle, albums, songs, done, failed, bytes, gone}`; `albums` is `[{id, hasCover, coverRev}]` for the cover, `songs` the number wanted, `gone`: no longer on the server. `forced`: "Offline mode" is on. `offline`: the app answers instead of the server, for whatever reason. `status`: `idle`, `running`, `waiting`. `reason` while waiting: `wifi`, `network`, `space`, `unauthorized`, else null. `bytes`, `free`, `others` (downloads of other people or servers) in bytes. |
| `downloadedSongs` | `all` or `added`, `removed` | Track IDs that are on the phone. `all` after `hello`, changes later. |
| `downloadProgress` | `active`, `bytes`, `speed` | Once a second while a download run is under way and the app is visible, and once with zeros when the run ends. `active`: songs whose transfer delivers, `bytes`: how much of those is on the phone, `speed`: bytes per second, over the last ten seconds. An older app never sends it. |
| `cache` | `limit`, `bytes`, `songs`, `mobile`, `playlists` | The song cache: its settings and how much is in it. After `hello` and on every change, at most once a second. |
| `error` | `code`, `title?` | `skipped`: the song `title` can't be played, the next one follows. `unplayable`: it can't be played and playback stopped. `offline`: the server can't be reached, playback is paused; play tries again. `unauthorized`: the sign-in is gone. |

The page ignores a `state` whose `ack` is older than its last `seq`: it was sent before the app knew what the listener wants. If a state names a `key` the page does not have, the page sends `sync`.

## Chromecasts on the phone's Wi-Fi

A server in a Docker bridge network receives no multicast and so [finds no Chromecast](casting.md#docker), and the WebView has no Google Cast SDK. The phone is on the same Wi-Fi as the devices, so the app looks itself (`cast/CastSearch.kt`):

- When the list of devices opens, the page sends `castSearch`. The app browses `_googlecast._tcp` with `NsdManager` for four seconds, holding a multicast lock. The search ends early when the app leaves the screen.
- Only devices on port 8009 with a private IPv4 address are listed, at most 32. Speaker groups use other ports and are left out, as the server can't be given them.
- The page shows one list: a device the server knows (same ID, else same address) appears as the server has it. Devices only the app found are shown to admins, because only they may add devices.
- A tap on such a device adds it on the server (`POST /api/cast/devices`, with the name, model and kind the app found) and starts casting there. A device stored without a model shows the one the app found, and the next tap of an admin saves it, if the device was added by IP address. If a device that was added by IP address shows up at another address, the new one is saved first.
- The server still does the casting, so it has to reach the device. If it can't, the page says so.

## Bluetooth devices

The list of devices has a section "Bluetooth" inside the app; a web page can't know these devices.

- Listed are the connected Bluetooth audio outputs that `AudioManager` names. Devices that are only paired are not: listing them needs the permission "Nearby devices", and an app can't connect them itself anyway. The list needs no permission.
- Which one the sound goes to is known from Android 13.
- A tap on a device or on "Choose Bluetooth device" opens Android's output switcher (Android 11 and later, otherwise the Bluetooth settings), which does the switching.
- The call profile of headsets is left out.

## The launcher icon

The icon takes the colours of the theme chosen in the web app. Android has no way to recolour it, so the manifest has one `activity-alias` for `.ui.WebActivity` per theme, each with its icon, and `AppIcon` enables the one that fits and disables the others. The default alias is called `.ui.MainActivity`, the name the activity had before: icons already on home screens point to that component and survive the update. The change happens when the app leaves the screen, not at the moment of choosing: the task disappears from the recents once, while music goes on; it does not happen while something the app opened (file chooser, browser, a setting) is on top. What a launcher does with an icon placed on the home screen is up to it.

## In the car

The tree is made for few taps and little reading. There are four tabs, all covers in groups with a heading:

- **Start:** everything plays with one tap. "Quick start" has "Continue" (the stored queue, where it stopped), the discovery mix, the liked songs shuffled and a radio of the current or last song. Then the daily mixes, then up to six other things heard lately, on any device.
- **Discover:** everything plays with one tap. Themes, each tile with the theme's icon, then radios: artists new to you, your top artists and artists from your likes. Without the server only the downloaded themes.
- **Playlists:** up to four heard lately (the liked songs first), your own, the shared ones. A tap opens the list.
- **Albums:** up to four heard lately, the eight newest, your top artists (each opens their albums, newest first) and albums to rediscover. Without the server the artists are those on the phone, and there is nothing to rediscover.

Inside a playlist, an album or the liked songs comes "Shuffle play" and then the first hundred songs in order; playing takes all of them. A tap on a song plays the list from there.

Search shows up to three artists and five albums as tiles and then the songs; "play ..." by voice finds the rest. Android Auto shows one line under the song title, so it reads "Artist · Album · Lossless"; "Lossless" stands there for the original or a download of a lossless file. Cars with Android built in show the artist there and the album on its own line, both as links to their pages: the artist's albums (for someone who is only on compilations, one row that plays their songs) and the album. They also carry a lossless mark. Links and mark have only been seen in such cars. The name of what is playing (mix, theme, playlist, album, artist, radio or the liked songs) goes to the car as the title of the queue, also for queues started on the phone; whether it is shown is up to the car.

### Like and dislike

The car and the notification have a like and a dislike button for the current song; one takes the other back. The server never offers a disliked song in mixes and radios again. Once the server has accepted a new dislike, the app goes on to the next song if that one is still playing, which counts as a skip; paused stays paused, and at the end of the queue it pauses. In a mix, theme or radio later entries of the same song are removed. Taking a dislike back skips nothing. If the request fails, nothing changes.

While a car is connected the buttons are, in this order: like, shuffle, radio, dislike. Android Auto shows the first ones beside the playback controls and the rest in its overflow menu. Without a car the order is like, dislike, shuffle, radio: the media controls of Android 13 and later have five places and no overflow: previous, play, next, like and dislike, so shuffle and radio are not there. Both read the same media session, so while a car is connected the phone's controls have the car's order too.

### Shuffle

The car and the notification have a button that shuffles the running queue and puts it back, like the one in the web app: the current song plays on, the songs after it are mixed, with the songs of one artist at least eight places apart where the list allows it; switching off restores the original order around the current song. There is none for a radio. Page and app tell each other the original order (`original`), so either can undo what the other shuffled.

### Starting by itself

When the phone connects to Android Auto, Fjolka goes on where it stopped, or plays the discovery mix if nothing is stored. Two ways lead there:

- Android Auto's own setting "Start music automatically" asks the last used media app to play.
- Android Auto connects to the app's media service. If the app sees that the phone is projecting to a car (`androidx.car.app.connection`), it starts by itself, once per drive: not when other audio is playing, and not again after the listener paused.

The switch "Start playing automatically" under Settings, Playback, card "In the car" (only shown inside the app), turns the second one off. The first belongs to Android Auto.

## Offline

The app keeps chosen music on the phone and works without the server: the same interface, limited to what is there, on the phone and in the car.

### Downloads

A download is a collection: an album, a playlist, the liked songs, a mix or a theme. Single songs go through a playlist. A song in several collections is stored once and deleted with the last of them.

- Files are in the app's private storage (`filesDir/downloads`), per server and person. The server says who it is with `serverId` in `GET /api/auth/status`, so a new address of the same server keeps the downloads. Signing out keeps them, but only the same person sees them again; others are only told how much space they take and can delete them.
- The download quality is a setting of its own (default `max`, Opus at 320 kbit/s; without ffmpeg on the server, or with `original`, the original file). It counts for new downloads. A downloaded song always plays from the phone, also online.
- They run as Android jobs, so they go on without the app on the screen: by default only on networks without a data limit. An interrupted original goes on where it stopped, a transcode starts over. A file counts only when it is complete.
- Collections are compared with the server when the app opens, after the page changed one, and once a day. New songs are loaded, songs that left are deleted. A collection that is gone on the server (404) stays on the phone until it is removed there, and is marked.
- Six songs load at a time; the server keeps one ffmpeg slot free for playback. While they do, the page also shows how much of them has arrived and how fast, as whole songs can take minutes on a slow line.
- Below 500 MB of free space downloads pause.

### The cache

Beside the downloads the app keeps a cache of songs, up to a size the listener sets (2 GB unless changed, or off). It is not a download: it shows up in no list, and the app decides what is in it.

- What goes in: songs that were played, the next songs of the queue, and up to half of it songs from recently played playlists, mixes and albums. The player loads some of the next songs on any network; more of them, and the playlists, only without a data limit. Loading more on mobile data can be switched on.
- What goes out: when the limit is reached, the song that wasn't heard for the longest time. Songs loaded ahead for playlists never push out the next songs of the queue.
- Files are whole streams in the quality that is set for playback, in `filesDir/songcache`, not in Android's cache folder, which the system may empty at any time. They are found by server, song, version of the file and quality, so a replaced song or another quality is loaded anew. The cache leaves 1 GB of the phone's storage free. Downloads go first: when space runs short for them, cached songs are deleted.
- A cached song needs no network, also in a queue that plays offline. Lists offline still show only downloads.
- Signing out or changing the server empties it.

### Without the server

The app is offline when there is no network, when `GET /api/health` doesn't answer within four seconds, or when the listener switched on "Offline mode". It looks again when the network changes, when the app is opened, and every 30 seconds while the app is visible or plays.

Then the app answers the page's requests itself (`shouldInterceptRequest`), with the same addresses and JSON as the server, from what is stored:

- the web app: its files are copied from the server when they changed (`GET /api/app/web` lists them),
- `GET /api/auth/status` (the last answer, plus `"offline": true`), `/api/me`, `/api/stats`, `/api/albums`, `/api/albums/{id}`, `/api/artists`, `/api/artists/{id}`, `/api/artists/{id}/tracks`, `/api/playlists`, `/api/playlists/shared`, `/api/playlists/{id}`, `/api/likes`, `/api/mixes`, `/api/mixes/{id}`, `/api/themes`, `/api/themes/{id}`, `/api/plays`, `/api/search` and the covers. Lists contain only downloaded songs, so there is nothing to grey out.
- everything else gets 503 with `"code": "offline"`.

The car's browse tree uses the same answers. In a queue that holds both, songs that aren't on the phone are skipped while offline. Plays are kept and sent later.

## Images of the page

The WebView's own cache is small and shared with everything else, so covers would be downloaded again and again. The app therefore answers the page's image requests itself (`covers/PageImages.kt`): `/api/albums/{id}/cover` and `/api/artists/{id}/image` with `size` and `v`, of the server's origin. Everything else goes through the WebView as usual.

- Files are in `cacheDir/pageimages`, at most 200 MB; the least recently used go first. The system may empty the folder. Signing out or changing the server does.
- A stored image comes without a request. One that is missing is fetched while the WebView reads it, and kept if it arrives whole with status 200; otherwise the page sees a failed image.
- `v` is the revision, so a new image has a new address. Only a cover in the music folder can change in place; the server doesn't call that one `immutable`. It is shown from the store and, when older than a day, asked for again with its `ETag` in the background.
- Offline, a stored cover also stands in for a download's missing one.

This is apart from the 512 px covers of the car and the notification (`covers/CoverCache.kt`).

## Updates

The Fjolka server brings the app that fits to it: the published container image contains the signed APK built from the same commit. Nothing else is asked, neither GitHub nor a store.

- `GET /api/app/android` (signed in) answers `{versionCode, versionName, size, sha256}`, or 404 when the server has no app, such as one built by hand. `GET /api/app/android/apk` is the file.
- The first installation: open Fjolka in the phone's browser. On Android a hint offers the app until it is closed; later it is under Settings, Apps, "Download".
- When it is opened, at most every four hours, and on "Check for updates" the app asks its server. A higher `versionCode` is downloaded and checked against `sha256`; on a network with a data limit only after a tap. There is no check in the background.
- The app then shows a hint (closed per version) and the version under Settings, Apps, each with "Install now". **An installation only starts with that tap**, and Android always asks for confirmation. Playback stops with the installation; the queue and the position are saved before. Declining leaves the version there to be installed.
- Before installing, the app checks the file's `sha256`, package name and version code.
- Android has to allow Fjolka once to install apps (`REQUEST_INSTALL_PACKAGES`); without it, "Install now" opens that setting.
- The app does not ask for `UPDATE_PACKAGES_WITHOUT_USER_ACTION`, and CI fails if a built APK does. Up to 0.5.1 it did, and installed updates by itself; Google Play Protect blocked such a build as harmful, presumably because of that right together with the one to install apps. A build with only the latter was rated safe.
- Android only accepts an update signed with the key of the installed app. A server can therefore withhold an update, but not slip in a foreign app.
- `versionCode` is the number of commits, so it grows along `main` and its tags.

**Older apps** (up to 0.5.1) update by themselves. The web app still shows them their settings: "Allow updates", "Update automatically", the progress and "Install now". The step to the first app that doesn't goes through that old updater, and Play Protect may warn there one last time. The new app then removes their jobs and settings.

### The signing key

CI signs with the repository secrets `ANDROID_KEYSTORE` (the PKCS #12 file in base64, alias `fjolka`) and `ANDROID_KEYSTORE_PASSWORD`, only for pushes to `main` and version tags. Without the secrets the image is built without an app. `android/create-signing-key.sh` creates the key and sets both secrets. **Keep a copy of the file and the password:** without them nobody can publish an update for the installed apps, and everyone would have to remove and install the app again.

## Building

JDK 21 and the Android SDK (`ANDROID_HOME`; Gradle fetches the platform it needs once the licences are accepted). No Android Studio needed.

```sh
cd android
./gradlew assembleDebug                      # app/build/outputs/apk/debug/app-debug.apk
./gradlew testDebugUnitTest lintDebug        # what CI runs
./gradlew connectedDebugAndroidTest          # on a device where the app is set up and signed in
```

A release build is signed when `FJOLKA_KEYSTORE` (path) and `FJOLKA_KEYSTORE_PASSWORD` are set, and takes `FJOLKA_VERSION_CODE` and `FJOLKA_VERSION_NAME` from the environment.

Debug builds get no updates. They are signed with the key of the machine that built them. An APK from another machine only installs after the old one was removed.

## Security

- The session cookie stays in the WebView's store. The app reads it for each request and sends it to the server's origin only, also on redirects.
- The bridge exists only on pages of that origin; links to other sites open in the browser.
- Covers, artist photos and the tiles the app draws are offered to the car and the notification by a read-only content provider that takes nothing but numbers and fixed words, such as the names of the theme icons.
- Plain HTTP is allowed, because many home servers have no TLS. Certificate errors are never skipped; an own certificate authority works when it is installed on the phone.

### Signing in

The app signs in on the page, with password and, if two-factor sign-in is on, a code. The page hides passkeys in the app: a WebView only passes them on when the app turns that on (`WebSettingsCompat.setWebAuthenticationSupport`) and the server's domain vouches for the app with a Digital Asset Links file (`/.well-known/assetlinks.json`). Going by developers' reports, Google's service fetches and caches that file, so it would presumably fail for servers that are only reachable at home. Nobody has tried it with Fjolka.

## Not there yet

- Passkeys, see [Signing in](#signing-in).
- F-Droid or Play Store.
- Lyrics, radios and new likes without the server.
- While the page is closed the app is not visible as a device to the person's other devices.
- Connecting a Spotify account leaves the app for the browser; do that step on a computer.
- Playlists play in the car without the suggestions mixed in.
- A transcoded song is only seekable by starting a new stream, which takes a moment.
