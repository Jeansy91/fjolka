# Playlists

A playlist is your own list of songs. You can share it, let Fjolka mix in discoveries and bring lists over from other services.

![A playlist](../screenshots/playlist.png)

## Create and fill

1. Open **Playlists** and choose **New playlist**.
2. Type a name and choose **Create**.
3. In the **⋯** menu of a song or album, choose **Add to playlist** and pick the list. **New playlist…** creates one on the spot.

If a song is already there, even from another album, Fjolka asks first. You can choose **Don't add**, **Add anyway** or, for several songs, **Add only new ones**.

To remove a song, open its menu and choose **Remove from playlist**.

The menu of your playlist has **Rename**, **Find duplicates** and **Delete playlist**. **Find duplicates** lists songs that are in the list more than once. Ticked entries are removed. Live versions and remixes count as separate songs. Deleting a playlist keeps the songs in the library.

## Share

Switch on **Share with others** on your playlist. Everyone with a profile on this server can then see and play it, but not change it. Shared lists of others appear under **Shared by others**. Choose **Save as my playlist** to get your own copy.

## Mix in discoveries

Switch on **Mix in discoveries** on a playlist, and fitting songs that are not in it appear between its songs, marked **Suggestion**. You can add a suggestion to the list or drop it. Intros, interludes, skits and outros are not suggested, unless you liked them.

Suggestions fit the playlist as a whole. Fjolka compares the genres of an artist with those of all artists in the list. A rap playlist gets no rock band just because it is famous. A list with rap and rock gets both. The further out your [discovery range](discover.md#set-the-discovery-range), the more other genres get in. An artist with inaccurate genres may be left out.

How often this happens is set under **Settings › Playback**, **Suggestions in playlists**: **Off**, **Few** (after every 5 songs), **Some** (every 3) or **Many** (every 2).

## Theme and genre playlists

On [Discover](discover.md#genres-and-themes) you can create playlists for a theme or genre. They are remixed by Fjolka. To keep the current songs, choose **Save as playlist**.

## Import a playlist

Choose **Playlists › Import playlist**. Songs that are already in the library are in your new playlist at once. The others are looked up and listed as missing, and move to their original place when they arrive.

Two ways to import:

- **Link or file**: paste a link to a playlist from Spotify, Deezer, YouTube Music or YouTube. The playlist must be public. You can also **Upload CSV file** (for example from Exportify or TuneMyMusic).
- **My playlists**: pick from your own lists and favorites at a service, as described below.

Before you confirm, you can set a **Playlist name** and these switches:

- **Load missing albums automatically**: Fjolka downloads the missing albums. Only shown if you have no request limits and downloads are set up. Otherwise you can [wish for albums](requests.md) afterwards.
- **Keep in sync with the original**: new songs of the original are added every day. Not available for files.

Without a connected account, Spotify may only show the first songs (about 100) of a long list. Fjolka tells you if the list was cut off.

### Import from Spotify

For your private and long playlists and your Liked Songs you connect your own account. You need **Spotify Premium** and about 3 minutes. Fjolka only reads and changes nothing at Spotify.

1. Open **Settings › Spotify** and choose **Connect Spotify**. A guide with 6 steps opens.
2. Choose **Open the Spotify dashboard**, sign in and choose "Create app".
3. For "App name" and "App description" write for example "Fjolka".
4. Under "Redirect URIs" enter exactly the address the guide shows (use **Copy**) and click "Add". If Spotify asks which API you use, choose "Web API". Accept the terms and click "Save".
5. In your new app, copy the **Client ID** from "Basic Information" and paste it into Fjolka. You don't need the secret.
6. Choose **Sign in at Spotify** and allow access.
7. What happens next depends on your server address:
   - With an `https://` address you usually land back in Fjolka and are connected.
   - Otherwise the browser shows a page that can't be loaded (`127.0.0.1`). That is expected. Copy the whole address from the address bar, paste it into Fjolka and choose **Connect**.

Then choose **Choose playlists** (or **Import playlist › My playlists › Spotify**), tick your lists and confirm. **Disconnect** removes the connection. Do the connecting in a browser on a computer, not in the Android app.

Spotify does not hand over other people's playlists in full. Tip: in Spotify, copy all songs of such a list into a new playlist of your own. That one imports completely.

### Import from Deezer

You don't sign in. Your Deezer profile has to be public.

1. Choose **Import playlist › My playlists › Deezer**. **Guide** walks you through it.
2. Open deezer.com, sign in, click your profile picture and choose "My profile". In the Deezer app: Profile, then Share, then Copy link.
3. If your profile is private, turn "Private profile" off in Deezer's privacy settings. You can switch it back after the import.
4. Paste the link into **Link to your Deezer profile** and choose **Connect profile**.
5. Tick favorites and playlists and confirm.

### Import from YouTube Music

YouTube Music has no open interface, so you upload an export from Google.

1. Open takeout.google.com with the Google account you use for YouTube Music.
2. Click "Deselect all" and tick only "YouTube and YouTube Music".
3. Click "All YouTube data included" and keep only "music" (the music library) and "playlists". Confirm with "OK".
4. Choose "Next step", "Export once" and ".zip", then "Create export". Google emails you a link. This takes minutes to hours.
5. Download the ZIP. Do not unpack it.
6. In Fjolka choose **Import playlist › My playlists › YouTube Music**, then **Upload export**.
7. Tick lists. If a list holds your liked songs, tick **These are my liked songs**.

Fjolka reads only the song lists. An export can't be synced. Upload a new one later and only new songs are added.

### Favorites become likes

When you import favorites, **Mark as liked songs in Fjolka** gives each song a heart. Fjolka never removes a heart. **Also create a playlist** makes a list too.

### Missing songs and sync

The playlist shows each missing song greyed out with its state, such as **Missing**, **Downloading** or **Not found**. **Wish for album** asks for it. The search button (**Search manually**) lets you pick the right song or album yourself.

**Playlists › Imports** lists all your imports, including favorites without a playlist. At the top of the playlist you can switch **Sync with the original daily** and, without request limits, **Load missing albums automatically**. The playlist menu has **Search for missing songs again**, **Sync now** and **Unlink from the original**. Songs you removed yourself do not come back.

More detail: [Playlist import](../playlist-import.md).
