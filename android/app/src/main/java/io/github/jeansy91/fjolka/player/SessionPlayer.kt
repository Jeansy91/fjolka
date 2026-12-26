@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka.player

import androidx.media3.common.C
import androidx.media3.common.ForwardingSimpleBasePlayer
import androidx.media3.common.MediaItem
import androidx.media3.common.MediaMetadata
import androidx.media3.common.Player
import androidx.media3.common.SimpleBasePlayer.PositionSupplier
import com.google.common.util.concurrent.Futures
import com.google.common.util.concurrent.ListenableFuture

/**
 * The player as the media session sees it (lock screen, headset, car). Its
 * positions are positions in the song even if the stream started later, every
 * song can be seeked, and all commands go through the controller, which counts
 * and reports the plays.
 */
class SessionPlayer(private val controller: PlayerController) : ForwardingSimpleBasePlayer(controller.player) {
    /** What the queue is called; the session shows it as the queue's title. */
    var queueTitle: String? = null
        set(value) {
            if (field == value) return
            field = value
            invalidateState()
        }

    override fun getState(): State {
        val state = super.getState()
        val builder = state.buildUpon()
        val commands = state.availableCommands.buildUpon()
            .removeAll(Player.COMMAND_SET_SHUFFLE_MODE, Player.COMMAND_SET_REPEAT_MODE, Player.COMMAND_SET_SPEED_AND_PITCH)
        queueTitle?.let { builder.setPlaylistMetadata(MediaMetadata.Builder().setTitle(it).build()) }
        val entry = controller.current
        if (entry != null && !state.timeline.isEmpty) {
            commands.addAll(
                Player.COMMAND_SEEK_IN_CURRENT_MEDIA_ITEM, Player.COMMAND_SEEK_BACK, Player.COMMAND_SEEK_FORWARD,
                Player.COMMAND_SEEK_TO_PREVIOUS, Player.COMMAND_PLAY_PAUSE,
            )
            val raw = controller.player
            val offset = { controller.current?.offsetMs ?: 0 }
            builder.setContentPositionMs(PositionSupplier { raw.contentPosition + offset() })
            builder.setContentBufferedPositionMs(PositionSupplier { raw.contentBufferedPosition + offset() })
            if (state.hasPositionDiscontinuity) {
                builder.setPositionDiscontinuity(state.positionDiscontinuityReason, state.discontinuityPositionMs + offset())
            }
            val index = controller.currentIndex
            val playlist = state.getPlaylist()
            if (index in playlist.indices) {
                val duration = if (entry.track.durationMs > 0) entry.track.durationMs * 1000 else C.TIME_UNSET
                val items = ArrayList(playlist)
                // A transcode comes without a length, so ExoPlayer takes it for a live
                // stream; for those the session tells no position and offers no seek bar.
                val item = items[index].buildUpon().setIsSeekable(true).setIsDynamic(false).setLiveConfiguration(null)
                if (duration != C.TIME_UNSET) item.setDurationUs(duration)
                items[index] = item.build()
                builder.setPlaylist(items)
            }
        }
        return builder.setAvailableCommands(commands.build()).build()
    }

    override fun handleSetPlayWhenReady(playWhenReady: Boolean): ListenableFuture<*> = done {
        if (playWhenReady) controller.play() else controller.pause()
    }

    override fun handlePrepare(): ListenableFuture<*> = done { controller.prepare() }

    override fun handleStop(): ListenableFuture<*> = done {
        controller.pause()
        controller.player.stop()
    }

    // The ExoPlayer outlives the session.
    override fun handleRelease(): ListenableFuture<*> = done {}

    override fun handleSeek(mediaItemIndex: Int, positionMs: Long, seekCommand: Int): ListenableFuture<*> = done {
        val position = if (positionMs == C.TIME_UNSET) 0 else positionMs
        if (mediaItemIndex == C.INDEX_UNSET) controller.seekTo(position) else controller.skipTo(mediaItemIndex, position)
    }

    override fun handleSetMediaItems(mediaItems: List<MediaItem>, startIndex: Int, startPositionMs: Long): ListenableFuture<*> = done {
        val entries = mediaItems.mapNotNull(MediaItems::entry)
        // Items without our tag come from nowhere we know.
        if (entries.size != mediaItems.size || entries.isEmpty()) return@done
        val index = if (startIndex == C.INDEX_UNSET) 0 else startIndex.coerceIn(0, entries.lastIndex)
        val position = if (startPositionMs == C.TIME_UNSET) 0 else startPositionMs
        if (entries.map { it.key } == controller.entries.map { it.key }) {
            // Resumption: the queue is loaded already, keep its play.
            controller.skipTo(index, if (position > 0) position else controller.positionMs)
        } else {
            controller.startQueue(entries.map { it.track }, index, entries[index].source ?: QueueSource(""), position)
        }
    }

    override fun handleAddMediaItems(index: Int, mediaItems: List<MediaItem>): ListenableFuture<*> = done {
        controller.add(index, mediaItems.mapNotNull { MediaItems.entry(it)?.track })
    }

    override fun handleRemoveMediaItems(fromIndex: Int, toIndex: Int): ListenableFuture<*> = done {
        controller.remove(fromIndex, toIndex)
    }

    override fun handleMoveMediaItems(fromIndex: Int, toIndex: Int, newIndex: Int): ListenableFuture<*> = done {
        controller.move(fromIndex, toIndex, newIndex)
    }

    // Nobody else may swap the streams.
    override fun handleReplaceMediaItems(fromIndex: Int, toIndex: Int, mediaItems: List<MediaItem>): ListenableFuture<*> = done {}

    private inline fun done(action: () -> Unit): ListenableFuture<*> {
        action()
        return Futures.immediateVoidFuture()
    }
}
