# Speakers and other devices

You can play on another phone or computer of yours, on a Chromecast or on an AirPlay speaker. This page shows how.

## Your devices

Open **Devices** in the player bar. On phones and tablets it is in the **⋯** menu. The panel shows **This device** and **Your other devices**, with what they play.

A device appears when Fjolka is open there and signed in with your profile. Then you can:

- **Continue here**: take over its queue on the device in your hand.
- **Send there**: move what you are playing to the other device.
- Use **Previous**, **Play/Pause** and **Next** on a device that is online.
- Rename it with the pencil, for example "Kitchen tablet".
- Forget an offline device with the trash icon.

Nothing stops playing unless you ask. When another device of yours plays and this one is quiet, the bar says **Playing on** and the device name.

If a browser blocks starting music by itself, press play on that device once.

The Android app shows as a device only while its page is open. It is named after your phone's model.

## Chromecast

Chromecasts that the server finds on its network are listed in the **Devices** panel under **Chromecast**.

1. Start a song.
2. Open **Devices** and pick the Chromecast.

The server then controls it, so the music goes on even when you close the browser. Play, pause, skip, seek, volume and the queue work from any browser. While it plays, the volume slider of the Chromecast is also in the **Devices** panel, under the device, so you can set it on phones and tablets; a tap on **Playing on ...** opens the panel. Some devices only control their volume themselves, and the panel says so. **Stop** ends it. **In use** means someone else is playing there; choosing it takes it over.

This only reaches devices in your home network. A radio is not refilled on a Chromecast: it plays the songs it already has. Restarting the server ends the playback.

No device listed? Choose **Search again**. If it stays empty, ask your admin. Admins can add a device by IP address, see [Playback and devices](../admin/playback.md).

### Other device

For a Chromecast that is not in your home network, the panel offers **Other device**. It works in Chrome or Edge, only on an `https://` address, and uses Google's own list of devices.

- The page must stay open while you cast.
- It needs **Google Cast in the browser** under **Settings › Playback** switched on. Then this browser loads a script from Google. Switch it off if you don't want that.
- Open Fjolka through the server's address, not through `localhost`.

## Music Assistant

If your admin connected Fjolka to Music Assistant, its players are in the **Devices** panel under **Music Assistant**. Pick one as you would a Chromecast. Fjolka hands the whole queue over, and Music Assistant plays it. Home Assistant then shows what plays and what comes next, and can control it.

- The player bar in Fjolka follows, also when somebody skips or changes the queue in Music Assistant or Home Assistant.
- A Chromecast that Music Assistant knows too is listed once, under **Music Assistant**.
- Start something else on that player outside Fjolka, and Fjolka lets go of it.
- Songs count for your listening history as always.

Setting it up is explained in [Playback and devices](../admin/playback.md#music-assistant-and-home-assistant).

## AirPlay

In Safari on iPhone, iPad and Mac an AirPlay icon appears in the player as soon as a device is nearby. On phones and tablets it is in the **⋯** menu. There is nothing to set up.

## Bluetooth and cars

In the Android app, **Devices** lists the Bluetooth speakers and headphones your phone is connected to. To switch, tap **Choose Bluetooth device**, which opens Android's own list. In the browser you switch in the settings of your phone or computer, because websites can't see Bluetooth devices. For the car see [Android Auto](apps.md#android-auto).

More detail: [Casting](../casting.md).
