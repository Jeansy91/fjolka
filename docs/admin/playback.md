# Playback and devices

This page covers what you as admin set up for listening: converting songs, the cache, casting, mobile apps and the Android app. How to use them is in [Speakers and other devices](../user/devices.md) and [Mobile apps](../user/apps.md).

## Converting songs

Fjolka sends the original file when it can. It converts with ffmpeg when the browser cannot play a format or when someone chose a lower quality. The image contains ffmpeg. The converted stream starts while ffmpeg is still working.

Each person picks the quality per device under **Settings › Playback**, **Streaming quality**:

| Setting | Bitrate |
|---------|---------|
| **Original** | the file as it is; converted only if the browser cannot play it |
| **Maximum** | 320 kbit/s |
| **High** | about 192 kbit/s |
| **Normal** | about 128 kbit/s |
| **Data saver** | about 64 kbit/s |

On a small server, `FJOLKA_TRANSCODE_WORKERS` limits how many conversions run at once. The default is half the number of CPU cores.

## Cache

Converted songs are kept in the cache volume (`/cache`), at most `FJOLKA_TRANSCODE_CACHE_SIZE`, by default `2G`. You may set a different size, for example `10G`.

The volume also holds thumbnails and covers. Some of those covers cannot be fetched again, so do not delete the whole volume. See [Backup and updates](backup-and-updates.md#what-to-back-up).

## Chromecast and AirPlay

**AirPlay** needs no setup. Safari shows an icon when a device is nearby.

**Chromecast** works in two ways. People pick devices behind **Devices** in the player bar.

1. **Devices found by the server.** The server controls them, so music plays on with the browser closed. The server must be able to see them.
2. **Other device** (Chrome and Edge). The browser controls the device. This needs HTTPS, see [Reverse proxy and HTTPS](reverse-proxy.md). It loads a script from Google; each person can switch that off under **Settings › Playback**.

A container in Docker's default network receives no multicast, so the server finds nothing. You have two options:

- Add each device by hand: open **Devices**, choose **Add a device by IP address** (admins only). Give the device a fixed address in your router. Only private network addresses are accepted.
- Run Fjolka with host networking. The database then has to be published on `127.0.0.1`, see [casting.md](../casting.md#docker).

The devices fetch songs from the address the playback was started with. Set `FJOLKA_CAST_URL` if they cannot reach it.

Devices show "Fjolka" while they play. There is nothing to set up.

## Music Assistant and Home Assistant

Home Assistant can't read the queue of a Chromecast. Music Assistant can show one, but only a queue it plays itself. So Fjolka can hand its queue over: Music Assistant plays it on the speaker you pick, and Home Assistant shows and controls it through its **Music Assistant** integration.

You need Music Assistant 2.11 or newer. It must reach Fjolka, and Fjolka must reach it.

1. In Fjolka open **Administration › Devices** and choose **Set up** under **Music Assistant**.
2. Enter the address of Music Assistant, for example `http://192.168.1.20:8095`.
3. In Music Assistant, signed in as an admin, open **Settings › Profile › Security**. Under **Long-lived access tokens** choose **Create new token**, and paste the token into Fjolka. It is valid for one year.
4. Check the address under which Music Assistant reaches Fjolka. `localhost` does not work.
5. Choose **Connect**. Fjolka adds itself to Music Assistant as an OpenSubsonic source.

Its players are then in the **Devices** panel for everybody. In Home Assistant, add the **Music Assistant** integration if you don't have it yet.

The player in Home Assistant shows the current song. The whole queue is in Music Assistant itself. For the next songs on a dashboard, add this to `configuration.yaml`, with the name of your player in place of `media_player.soundbar`, and restart Home Assistant:

```yaml
template:
  - triggers:
      - trigger: state
        entity_id: media_player.soundbar
      - trigger: time_pattern
        minutes: "/1"
    actions:
      - action: music_assistant.get_queue
        target:
          entity_id: media_player.soundbar
        data:
          limit: 500
        response_variable: answer
    sensor:
      - name: "Soundbar queue"
        unique_id: soundbar_queue
        icon: mdi:playlist-music
        state: "{{ (answer.values() | first)['items'] }}"
        attributes:
          next: >
            {% set q = answer.values() | first %}
            {% set ns = namespace(list=[]) %}
            {% for i in (q.queue_items | default([]))[((q.current_index or 0) + 1):][:10] %}
              {% set ns.list = ns.list + [i.name] %}
            {% endfor %}
            {{ ns.list }}
```

Then add a **Markdown** card that lists the next ten songs:

```yaml
type: markdown
title: Up next
content: |
  {% for s in state_attr('sensor.soundbar_queue', 'next') or [] %}
  {{ loop.index }}. {{ s }}
  {% endfor %}
```

Good to know:

- Music Assistant reads in your library once, which takes a while for a big one. Playing works right away.
- The source uses an app password of the admin who set it up, so Music Assistant also shows their playlists and favourites. Changing that person's password revokes it. Then choose **Connect again** under **Administration › Devices**.
- Fjolka switches off repeat and autoplay of the queue it takes over in Music Assistant.
- The speaker shows the name Music Assistant gives it, not "Fjolka".
- The address and token are stored in the database, the token encrypted.

## Subsonic apps

Apps such as Symfonium, DSub, Substreamer and Feishin connect to the server address; the API is under `/rest`. There is nothing to switch on. Each person creates an app password under **Settings › Apps**.

Set `FJOLKA_SECRET_KEY` so that the key for these passwords is not stored next to them in the database. Supported functions are listed in [subsonic.md](../subsonic.md).

## Android app

Fjolka has its own Android app with background playback, downloads and Android Auto. It is a prototype.

- The server hands it out. The published image contains the app that fits the server version. An image you build yourself has none.
- People install it from their own server: on the phone, open Fjolka in the browser and go to **Settings › Apps**, **Download**. Android asks once to allow the installation.
- When it is opened, the app looks for a new version and offers to install it with a tap. After updating the server, the apps follow once their owners do that.
- Away from home the phone needs HTTPS or a VPN to reach the server.

Details are in [android.md](../android.md).
