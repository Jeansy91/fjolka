@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka.player

import android.content.Context
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Bundle
import androidx.core.net.toUri
import androidx.media3.common.MediaItem
import androidx.media3.common.MediaMetadata
import io.github.jeansy91.fjolka.R
import io.github.jeansy91.fjolka.covers.CoverProvider
import io.github.jeansy91.fjolka.data.Track

/** The MediaItems of songs. */
object MediaItems {
    /** Starts of browse IDs that the playing song links to, see BrowseTree. */
    const val ALBUM = "album/"
    const val ARTIST_ALBUMS = "albums/artist/"

    // Keys of androidx.car.app.mediaextensions.MetadataExtras.
    const val SUBTITLE_LINK = "androidx.car.app.mediaextensions.KEY_SUBTITLE_LINK_MEDIA_ID"
    const val DESCRIPTION_LINK = "androidx.car.app.mediaextensions.KEY_DESCRIPTION_LINK_MEDIA_ID"
    const val FORMAT_ICON_LARGE = "androidx.car.app.mediaextensions.KEY_CONTENT_FORMAT_TINTABLE_LARGE_ICON_URI"
    const val FORMAT_ICON_SMALL = "androidx.car.app.mediaextensions.KEY_CONTENT_FORMAT_TINTABLE_SMALL_ICON_URI"

    /** A drawable as other apps can load it. */
    fun drawable(context: Context, id: Int): Uri =
        "android.resource://${context.packageName}/drawable/${context.resources.getResourceEntryName(id)}".toUri()

    fun metadata(track: Track): MediaMetadata.Builder = MediaMetadata.Builder()
        .setTitle(track.title)
        .setArtist(track.artist)
        .setSubtitle(track.artist)
        .setAlbumTitle(track.albumTitle)
        .setDurationMs(track.durationMs.takeIf { it > 0 })
        .setArtworkUri(if (track.hasCover) CoverProvider.uri(track.albumId, track.coverRev) else null)
        .setMediaType(MediaMetadata.MEDIA_TYPE_MUSIC)
        .setIsBrowsable(false)
        .setIsPlayable(true)

    /** An item of the player. */
    fun of(context: Context, entry: Entry): MediaItem = MediaItem.Builder()
        .setMediaId("track/${entry.track.id}")
        .setUri(entry.url.toUri())
        .setTag(entry)
        // Only a stream of the whole song is kept, see CachingDataSource.
        .setCustomCacheKey(entry.cacheKey.takeIf { !entry.local && entry.offsetMs == 0L })
        .setMediaMetadata(playing(context, entry))
        .build()

    // What the car shows of the song that plays: the line under its title, links to its pages and the lossless mark.
    private fun playing(context: Context, entry: Entry): MediaMetadata {
        val track = entry.track
        val metadata = metadata(track)
        // Android Auto shows one line under the title. Cars with Android built in show album and mark
        // by themselves, and would link that whole line to the artist.
        if (!context.packageManager.hasSystemFeature(PackageManager.FEATURE_AUTOMOTIVE)) {
            val line = listOf(track.artist, track.albumTitle, if (entry.lossless) "Lossless" else "")
            // Without a display title, the car reads the artist instead of the subtitle.
            metadata.setDisplayTitle(track.title).setSubtitle(line.filter { it.isNotBlank() }.joinToString(" · "))
        }
        val extras = Bundle()
        if (track.artistId > 0) extras.putString(SUBTITLE_LINK, "$ARTIST_ALBUMS${track.artistId}")
        if (track.albumTitle.isNotBlank()) {
            metadata.setDescription(track.albumTitle)
            if (track.albumId > 0) extras.putString(DESCRIPTION_LINK, "$ALBUM${track.albumId}")
        }
        if (entry.lossless) {
            // Strings, not Uris: the car reads nothing else.
            extras.putString(FORMAT_ICON_LARGE, drawable(context, R.drawable.ic_lossless_large).toString())
            extras.putString(FORMAT_ICON_SMALL, drawable(context, R.drawable.ic_lossless_small).toString())
        }
        return metadata.setExtras(extras).build()
    }

    fun entry(item: MediaItem?): Entry? = item?.localConfiguration?.tag as? Entry
}
