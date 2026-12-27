@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka.service

import android.content.Context
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.session.LibraryResult
import androidx.media3.session.MediaLibraryService.LibraryParams
import androidx.media3.session.MediaLibraryService.MediaLibrarySession
import androidx.media3.session.MediaSession
import androidx.media3.session.MediaSession.ControllerInfo
import androidx.media3.session.MediaSession.MediaItemsWithStartPosition
import androidx.media3.session.SessionCommand
import androidx.media3.session.SessionError
import androidx.media3.session.SessionResult
import com.google.common.collect.ImmutableList
import com.google.common.util.concurrent.Futures
import com.google.common.util.concurrent.ListenableFuture
import com.google.common.util.concurrent.SettableFuture
import io.github.jeansy91.fjolka.Fjolka
import io.github.jeansy91.fjolka.R
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.net.ApiException
import io.github.jeansy91.fjolka.player.MediaItems
import io.github.jeansy91.fjolka.player.PlayerController

/** What browsers and controllers may ask of the session. */
class LibraryCallback(
    private val context: Context,
    private val tree: BrowseTree,
    private val controller: PlayerController,
    /** Android Auto connected. */
    private val onCar: () -> Unit,
    /** Something to play is being loaded; false: it came to nothing. */
    private val onLoading: (Boolean) -> Unit,
) : MediaLibrarySession.Callback {
    private val prefs = Prefs(context)
    private val main = Handler(Looper.getMainLooper())

    override fun onConnect(session: MediaSession, info: ControllerInfo): MediaSession.ConnectionResult {
        if (session.isAutoCompanionController(info)) main.post(onCar)
        val builder = MediaSession.ConnectionResult.AcceptedResultBuilder(session, info)
        // Ratings and radio change data: not for controllers the system doesn't trust.
        if (!info.isTrusted && !session.isAutoCompanionController(info) && !session.isAutomotiveController(info)) {
            return builder.build()
        }
        // The car may do everything, also where the system doesn't list it as trusted:
        // by default Media3 would silently drop its play and pause then.
        return builder
            .setAvailablePlayerCommands(MediaSession.ConnectionResult.DEFAULT_PLAYER_COMMANDS)
            .setAvailableSessionCommands(MediaSession.ConnectionResult.DEFAULT_SESSION_AND_LIBRARY_COMMANDS.buildUpon().add(LIKE).add(DISLIKE).add(SHUFFLE).add(RADIO).build())
            .build()
    }

    override fun onCustomCommand(
        session: MediaSession,
        info: ControllerInfo,
        command: SessionCommand,
        args: Bundle,
    ): ListenableFuture<SessionResult> {
        when (command.customAction) {
            LIKE.customAction -> controller.toggleLike()
            DISLIKE.customAction -> controller.toggleDislike()
            SHUFFLE.customAction -> controller.toggleShuffle()
            RADIO.customAction -> controller.startRadioOfCurrent()
            else -> return Futures.immediateFuture(SessionResult(SessionError.ERROR_NOT_SUPPORTED))
        }
        return Futures.immediateFuture(SessionResult(SessionResult.RESULT_SUCCESS))
    }

    override fun onGetLibraryRoot(
        session: MediaLibrarySession,
        browser: ControllerInfo,
        params: LibraryParams?,
    ): ListenableFuture<LibraryResult<MediaItem>> =
        Futures.immediateFuture(LibraryResult.ofItem(tree.root(), params))

    override fun onGetItem(
        session: MediaLibrarySession,
        browser: ControllerInfo,
        mediaId: String,
    ): ListenableFuture<LibraryResult<MediaItem>> {
        // Root and tabs need no server.
        val fixed = if (mediaId == BrowseTree.ROOT) tree.root() else tree.tabs().firstOrNull { it.mediaId == mediaId }
        if (fixed != null) return Futures.immediateFuture(LibraryResult.ofItem(fixed, null))
        // What the links of the playing song lead to.
        return answer {
            tree.item(mediaId)?.let { LibraryResult.ofItem(it, null) } ?: LibraryResult.ofError(SessionError.ERROR_NOT_SUPPORTED)
        }
    }

    override fun onGetChildren(
        session: MediaLibrarySession,
        browser: ControllerInfo,
        parentId: String,
        page: Int,
        pageSize: Int,
        params: LibraryParams?,
    ): ListenableFuture<LibraryResult<ImmutableList<MediaItem>>> {
        if (prefs.origin == null) return Futures.immediateFuture(LibraryResult.ofError(setupError()))
        // Here, on the main thread: the tree loads in the background.
        val queued = controller.current?.track
        return library({ tree.children(parentId, queued) }, page, pageSize, params)
    }

    override fun onSearch(
        session: MediaLibrarySession,
        browser: ControllerInfo,
        query: String,
        params: LibraryParams?,
    ): ListenableFuture<LibraryResult<Void>> {
        Fjolka.io.execute {
            val count = try {
                tree.results(query).size
            } catch (_: Exception) {
                0
            }
            main.post { session.notifySearchResultChanged(browser, query, count, params) }
        }
        return Futures.immediateFuture(LibraryResult.ofVoid())
    }

    override fun onGetSearchResult(
        session: MediaLibrarySession,
        browser: ControllerInfo,
        query: String,
        page: Int,
        pageSize: Int,
        params: LibraryParams?,
    ): ListenableFuture<LibraryResult<ImmutableList<MediaItem>>> = library({ tree.results(query) }, page, pageSize, params)

    private fun library(
        load: () -> List<MediaItem>,
        page: Int,
        pageSize: Int,
        params: LibraryParams?,
    ): ListenableFuture<LibraryResult<ImmutableList<MediaItem>>> = answer {
        val all = load()
        val from = page.toLong() * pageSize
        // A transaction can't carry thousands of rows; playing a list still plays all of it.
        val size = minOf(pageSize, MAX_ROWS)
        val rows = if (from >= all.size) emptyList() else all.subList(from.toInt(), minOf(all.size.toLong(), from + size).toInt())
        LibraryResult.ofItemList(ImmutableList.copyOf(rows), params)
    }

    // In the background, with what went wrong as an error the car can show.
    private fun <T : Any> answer(load: () -> LibraryResult<T>): ListenableFuture<LibraryResult<T>> {
        val result = SettableFuture.create<LibraryResult<T>>()
        Fjolka.io.execute {
            result.set(
                try {
                    load()
                } catch (e: ApiException) {
                    LibraryResult.ofError(if (e.status == 401) signInError() else serverError())
                } catch (_: Exception) {
                    LibraryResult.ofError(serverError())
                },
            )
        }
        return result
    }

    // A tapped row or a spoken request becomes a whole queue.
    override fun onSetMediaItems(
        session: MediaSession,
        info: ControllerInfo,
        mediaItems: List<MediaItem>,
        startIndex: Int,
        startPositionMs: Long,
    ): ListenableFuture<MediaItemsWithStartPosition> {
        val first = mediaItems.firstOrNull() ?: return Futures.immediateFailedFuture(IllegalArgumentException("nothing"))
        val query = first.requestMetadata.searchQuery
        // "Play music": spoken without saying what, or a search for nothing. And "Continue".
        val anything = query?.isBlank()
            ?: (first.mediaId == BrowseTree.RESUME || first.mediaId.isEmpty() && first.requestMetadata.mediaUri == null)
        if (anything) {
            return if (controller.entries.isNotEmpty()) Futures.immediateFuture(queued()) else discoveryMix()
        }
        val result = SettableFuture.create<MediaItemsWithStartPosition>()
        Fjolka.io.execute {
            try {
                val selection = if (query == null) tree.select(first.mediaId) else tree.spoken(query)
                result.set(items(selection))
            } catch (e: Exception) {
                result.setException(e)
            }
        }
        return result
    }

    override fun onAddMediaItems(
        mediaSession: MediaSession,
        controller: ControllerInfo,
        mediaItems: List<MediaItem>,
    ): ListenableFuture<List<MediaItem>> {
        val result = SettableFuture.create<List<MediaItem>>()
        Fjolka.io.execute {
            try {
                result.set(
                    mediaItems.flatMap { item ->
                        val selection = tree.select(item.mediaId) ?: return@flatMap emptyList()
                        listOf(MediaItems.of(context, this.controller.build(0, selection.tracks[selection.index], queue = selection.source)))
                    },
                )
            } catch (e: Exception) {
                result.setException(e)
            }
        }
        return result
    }

    override fun onPlaybackResumption(
        mediaSession: MediaSession,
        controller: ControllerInfo,
        isForPlayback: Boolean,
    ): ListenableFuture<MediaItemsWithStartPosition> =
        when {
            this.controller.entries.isNotEmpty() -> Futures.immediateFuture(queued())
            // Only asked what there is (after a reboot): not worth a request.
            !isForPlayback -> Futures.immediateFailedFuture(UnsupportedOperationException("nothing stored"))
            else -> discoveryMix()
        }

    // "Play" with nothing stored. It takes a moment: the service has to stay.
    private fun discoveryMix(): ListenableFuture<MediaItemsWithStartPosition> {
        val result = SettableFuture.create<MediaItemsWithStartPosition>()
        onLoading(true)
        Fjolka.io.execute {
            try {
                result.set(items(tree.discoveryMix()))
            } catch (e: Exception) {
                main.post { onLoading(false) }
                result.setException(e)
            }
        }
        return result
    }

    private fun items(selection: Selection?): MediaItemsWithStartPosition {
        requireNotNull(selection) { "nothing to play" }
        val items = selection.tracks.map { MediaItems.of(context, controller.build(0, it, queue = selection.source)) }
        return MediaItemsWithStartPosition(items, selection.index, C.TIME_UNSET)
    }

    private fun queued() = MediaItemsWithStartPosition(
        controller.entries.map { MediaItems.of(context, it) }, controller.currentIndex, controller.positionMs,
    )

    private fun setupError() = SessionError(SessionError.ERROR_SESSION_SETUP_REQUIRED, context.getString(R.string.car_sign_in))
    private fun signInError() = SessionError(SessionError.ERROR_SESSION_AUTHENTICATION_EXPIRED, context.getString(R.string.car_sign_in))
    private fun serverError() = SessionError(SessionError.ERROR_IO, context.getString(R.string.car_offline))

    companion object {
        val LIKE = SessionCommand("io.github.jeansy91.fjolka.LIKE", Bundle.EMPTY)
        val DISLIKE = SessionCommand("io.github.jeansy91.fjolka.DISLIKE", Bundle.EMPTY)
        val SHUFFLE = SessionCommand("io.github.jeansy91.fjolka.SHUFFLE", Bundle.EMPTY)
        val RADIO = SessionCommand("io.github.jeansy91.fjolka.RADIO", Bundle.EMPTY)
        const val MAX_ROWS = 500
    }
}
