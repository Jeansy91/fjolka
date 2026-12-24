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
) : MediaLibrarySession.Callback {
    private val prefs = Prefs(context)
    private val main = Handler(Looper.getMainLooper())

    override fun onConnect(session: MediaSession, info: ControllerInfo): MediaSession.ConnectionResult {
        val builder = MediaSession.ConnectionResult.AcceptedResultBuilder(session, info)
        val defaults = builder.build()
        // Like and radio change data: not for controllers the system doesn't trust.
        if (!info.isTrusted && !session.isAutoCompanionController(info) && !session.isAutomotiveController(info)) {
            return defaults
        }
        return builder
            .setAvailableSessionCommands(defaults.availableSessionCommands.buildUpon().add(LIKE).add(RADIO).build())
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
        val item = if (mediaId == BrowseTree.ROOT) tree.root() else tree.tabs().firstOrNull { it.mediaId == mediaId }
        return Futures.immediateFuture(
            if (item != null) LibraryResult.ofItem(item, null) else LibraryResult.ofError(SessionError.ERROR_NOT_SUPPORTED),
        )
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
        return library({ tree.children(parentId) }, page, pageSize, params)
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
    ): ListenableFuture<LibraryResult<ImmutableList<MediaItem>>> {
        val result = SettableFuture.create<LibraryResult<ImmutableList<MediaItem>>>()
        Fjolka.io.execute {
            result.set(
                try {
                    val all = load()
                    val from = page.toLong() * pageSize
                    // A transaction can't carry thousands of rows; playing a list still plays all of it.
                    val size = minOf(pageSize, MAX_ROWS)
                    val rows = if (from >= all.size) emptyList() else all.subList(from.toInt(), minOf(all.size.toLong(), from + size).toInt())
                    LibraryResult.ofItemList(ImmutableList.copyOf(rows), params)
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
        if (query != null && query.isBlank() && controller.entries.isNotEmpty()) return Futures.immediateFuture(queued())
        val result = SettableFuture.create<MediaItemsWithStartPosition>()
        Fjolka.io.execute {
            try {
                val selection = when {
                    query == null -> tree.select(first.mediaId.ifEmpty { "-" })
                    query.isBlank() -> tree.discoveryMix()
                    else -> tree.spoken(query)
                } ?: throw IllegalArgumentException("nothing to play")
                val items = selection.tracks.map { MediaItems.of(controller.build(0, it, queue = selection.source)) }
                result.set(MediaItemsWithStartPosition(items, selection.index, C.TIME_UNSET))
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
                        listOf(MediaItems.of(this.controller.build(0, selection.tracks[selection.index], queue = selection.source)))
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
        if (this.controller.entries.isEmpty()) {
            Futures.immediateFailedFuture(UnsupportedOperationException("nothing stored"))
        } else {
            Futures.immediateFuture(queued())
        }

    private fun queued() = MediaItemsWithStartPosition(
        controller.entries.map(MediaItems::of), controller.currentIndex, controller.positionMs,
    )

    private fun setupError() = SessionError(SessionError.ERROR_SESSION_SETUP_REQUIRED, context.getString(R.string.car_sign_in))
    private fun signInError() = SessionError(SessionError.ERROR_SESSION_AUTHENTICATION_EXPIRED, context.getString(R.string.car_sign_in))
    private fun serverError() = SessionError(SessionError.ERROR_IO, context.getString(R.string.car_offline))

    companion object {
        val LIKE = SessionCommand("io.github.jeansy91.fjolka.LIKE", Bundle.EMPTY)
        val RADIO = SessionCommand("io.github.jeansy91.fjolka.RADIO", Bundle.EMPTY)
        const val MAX_ROWS = 500
    }
}
