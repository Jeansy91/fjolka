@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka.player

import androidx.core.net.toUri
import androidx.media3.common.MediaItem
import androidx.media3.common.MediaMetadata
import io.github.jeansy91.fjolka.covers.CoverProvider
import io.github.jeansy91.fjolka.data.Track

/** The MediaItems of songs. */
object MediaItems {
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

    fun of(entry: Entry): MediaItem = MediaItem.Builder()
        .setMediaId("track/${entry.track.id}")
        .setUri(entry.url.toUri())
        .setTag(entry)
        // Only a stream of the whole song is kept, see CachingDataSource.
        .setCustomCacheKey(entry.cacheKey.takeIf { !entry.local && entry.offsetMs == 0L })
        .setMediaMetadata(metadata(entry.track).build())
        .build()

    fun entry(item: MediaItem?): Entry? = item?.localConfiguration?.tag as? Entry
}
