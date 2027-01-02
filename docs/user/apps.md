# Mobile apps

You can use Fjolka in your phone's browser. For music with the screen off, offline listening and the car there is the Android app. On other phones, or if you prefer another player, use a Subsonic app.

## Android app

The app is still a **prototype**. It shows the same pages as the browser and plays with its own player, so music goes on with the screen off and after you swipe the app away. It has controls on the lock screen and your headset. It needs Android 8 or newer.

### Get the app

1. On your Android phone, open your server in the browser and sign in.
2. Tap **Download** in the hint **Fjolka as an app**, or go to **Settings › Apps** and tap **Download** under **Fjolka for Android**. **Instructions** shows the steps.
3. Open the downloaded file. Android asks once whether your browser may install apps. Allow it and tap "Install".
4. Open Fjolka, enter your server address, for example `https://music.example.com`, and tap **Connect**.
5. Sign in as usual.

No download offered? Your server may not have the app. Ask your admin, see [Playback and devices](../admin/playback.md). Version releases on [GitHub](https://github.com/Jeansy91/fjolka/releases) also have the APK attached.

To change the server later, long-press the app icon and choose **Change server**.

### Updates

New versions come from your server. When there is one, the app shows a hint; it is also under **Settings › Apps**, with **Check for updates**.

Tap **Install now** and confirm Android's question. Playback stops while the app updates. The first time, the app opens an Android setting instead: allow Fjolka to install apps there, go back and tap **Install now** again. While a new version downloads, a bar shows how much is loaded.

The app installs nothing without your tap. If it still shows **Update automatically**, it is an older one that installs the next version by itself. Google Play Protect may warn about it one last time; after that update the steps above apply.

### Offline music

In the app, albums, playlists, liked songs, mixes and themes have a download arrow. Tap it to keep that music on the phone.

**Settings › Downloads** in the app shows what is stored and how much space it takes. There you can set:

- **Download quality** (default **Maximum**).
- **Only on Wi-Fi** (on by default).
- **Offline mode**: play only what is on the phone.
- **Look for new songs now** and **Remove all downloads**.

Downloads follow the original: new songs are fetched and removed ones are deleted. Below 500 MB of free space downloads pause.

The app also has a **Cache** of songs you played or might play soon, 2 GB unless you change it. It cleans up by itself.

Without a connection you see **Library** and **Playlists** with your downloads. Your plays are sent later. Lyrics, radios and new likes need the server.

### Android Auto

Android Auto hides apps that are not from the Play Store until you allow them. In the app, **Settings › Playback** has **How to set up Android Auto**. The steps:

1. In your phone's settings, search for "Android Auto" and open it.
2. Tap "Version" at the very bottom several times (about ten) and confirm the developer settings.
3. Open "Developer settings" from the three-dot menu and switch on "Unknown sources".
4. Connect the car. If Fjolka is missing, check "Customize launcher" in the Android Auto settings.

In the car there are four pages, plus search and voice:

- **Start:** go on where you stopped, the discovery mix, liked songs shuffled, a radio of the current song, your daily mixes and what you heard lately.
- **Discover:** themes and artist radios.
- **Playlists:** recently played, your own and shared ones.
- **Albums:** recently played, new in the library, by artist, and some to rediscover.

There are buttons to like, shuffle, start a radio and dislike.

Under the title of the current song, Android Auto shows artist, album and "Lossless" for lossless music. In some cars with Android built in, you can instead tap the artist or the album to open their page, and lossless music carries a mark.

**Start playing automatically** (under **Settings › Playback**, **In the car**) lets Fjolka go on where you stopped when the phone connects. To reach your server on the road, you need an `https://` address or a VPN. Ask your admin, or download music beforehand.

More detail: [Android app](../android.md).

## Home Assistant

Home Assistant can show what plays on your Chromecast or speaker, and what comes next. Open **Settings › Apps** and choose **Set up** on the card **Home Assistant**. The guide has three steps:

1. Choose the device and create the key.
2. Paste the block into `configuration.yaml` and restart Home Assistant.
3. Add the card to your dashboard.

The key can only read this. It cannot control anything. It only sees music you started through Fjolka's device list, not **Other device**. Changing your password deletes the key. More detail: [Casting](../casting.md#home-assistant).

## Subsonic apps

Fjolka speaks the Subsonic protocol, so apps such as Symfonium, DSub, Substreamer or Feishin work. They need their own **app password**. Your login password does not work there.

### Set up, with Symfonium as an example

1. In the web app open **Settings › Apps**.
2. Under **Name of the app or device** type for example "Symfonium on my phone" and choose **Create app password**.
3. Copy the password now. It is shown only once.
4. In Symfonium add a new media provider of the Subsonic kind.
5. Enter the **Server address** and **Username** shown on the Fjolka page, and the app password as password.
6. Let the app sync your library.

Other apps work the same way. Some accept the app password as an "API key" and need no username.

Good to know:

- A star in the app is a heart in Fjolka. Dislikes are only in Fjolka's own apps.
- Your daily mixes and the discovery mix show up as read-only playlists.
- An "instant mix" or "radio" button uses Fjolka's radio.
- Use one app password per app. **Revoke** signs that app out. Changing your account password revokes all of them.

More detail: [Subsonic API](../subsonic.md).
