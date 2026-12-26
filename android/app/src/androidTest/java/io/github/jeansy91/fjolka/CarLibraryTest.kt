@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka

import android.content.ComponentName
import android.content.Context
import android.graphics.BitmapFactory
import android.net.Uri
import android.os.Bundle
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.util.Log
import androidx.media3.common.MediaItem
import androidx.media3.common.Player
import androidx.media3.session.CommandButton
import androidx.media3.session.LibraryResult
import androidx.media3.session.MediaBrowser
import androidx.media3.session.SessionResult
import androidx.media3.session.SessionToken
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.common.util.concurrent.ListenableFuture
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.service.LibraryCallback
import io.github.jeansy91.fjolka.service.PlaybackService
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeTrue
import org.junit.Test
import org.junit.runner.RunWith
import java.util.concurrent.TimeUnit

/**
 * Walks through the app as Android Auto does, against the real server and data:
 * the app must be set up and signed in on the device, otherwise it is skipped.
 * It plays music, records plays and likes a song, and leaves the queue playing.
 */
@RunWith(AndroidJUnit4::class)
class CarLibraryTest {
    private val instrumentation = InstrumentationRegistry.getInstrumentation()
    private val app: Context = instrumentation.targetContext
    private lateinit var browser: MediaBrowser

    @Test
    fun theCarCanBrowsePlayAndLike() {
        assumeTrue("The app isn't set up on this device", Prefs(app).origin != null)
        val token = SessionToken(app, ComponentName(app, PlaybackService::class.java))
        browser = await(onMain { MediaBrowser.Builder(app, token).buildAsync() })
        try {
            val tabs = browse()
            artwork(tabs.getValue("albums").filter { it.mediaId.startsWith("album/") })
            playFromPlaylist(tabs.getValue("playlists"))
            shuffle()
            search("Fjordlicht")
            radio(tabs.getValue("discover").filter { it.mediaId.startsWith("radio/") })
            like()
            logState("done")
            // Time for the queue to be written to disk.
            SystemClock.sleep(3000)
        } finally {
            onMain { browser.release() }
        }
    }

    // The tree two levels deep; returns the tabs' children by the tab's ID.
    private fun browse(): Map<String, List<MediaItem>> {
        val root = value(onMain { browser.getLibraryRoot(null) })
        val tabs = children(root.mediaId)
        assertEquals(listOf("home", "discover", "playlists", "albums"), tabs.map { it.mediaId })
        return tabs.associate { tab ->
            log("", tab)
            val rows = children(tab.mediaId)
            rows.forEach { log("    ", it) }
            tab.mediaId to rows
        }
    }

    private fun artwork(albums: List<MediaItem>) {
        val uri = albums.firstNotNullOfOrNull { it.mediaMetadata.artworkUri }
        assertNotNull("no album with a cover", uri)
        val own = instrumentation.context.contentResolver.openInputStream(uri!!)!!.use { it.readBytes() }
        assertDecodes("own user", own)
        // The test shares the app's user; the shell is someone else, like Android Auto.
        assertDecodes("shell user", shellRead(uri))
    }

    private fun shellRead(uri: Uri): ByteArray {
        val output = instrumentation.uiAutomation.executeShellCommand("content read --uri $uri")
        return ParcelFileDescriptor.AutoCloseInputStream(output).use { it.readBytes() }
    }

    private fun assertDecodes(who: String, bytes: ByteArray) {
        val bitmap = BitmapFactory.decodeByteArray(bytes, 0, bytes.size)
        assertNotNull("cover read by the $who is no picture (${bytes.size} bytes)", bitmap)
        Log.i(TAG, "cover read by the $who: ${bitmap!!.width}x${bitmap.height}")
    }

    private fun playFromPlaylist(playlists: List<MediaItem>) {
        // Own playlists count their songs, shared ones name their owner.
        val count = Regex("[0-9]+ Songs?", RegexOption.IGNORE_CASE)
        val list = playlists.firstOrNull { it.mediaId.startsWith("playlist/") && count.matches(it.mediaMetadata.subtitle ?: "") }
        assertNotNull("no own playlist", list)
        val rows = children(list!!.mediaId)
        assertEquals("${list.mediaId}/shuffle", rows.firstOrNull()?.mediaId)
        val songs = rows.filter { "/track/" in it.mediaId }
        assertTrue("the playlist ${list.mediaId} is empty", songs.isNotEmpty())
        val song = songs.first()
        play(song)
        val title = song.mediaMetadata.title.toString()
        waitFor("$title to play", PLAY_MS) { browser.isPlaying && currentTitle() == title }
        val first = onMain { browser.currentPosition }
        waitFor("the position to advance") { browser.currentPosition > first + 1000 }

        val duration = onMain { browser.duration }
        val target = if (duration > 40_000) 30_000L else duration / 2
        onMain { browser.seekTo(target) }
        waitFor("the seek to $target ms") { browser.isPlaying && browser.currentPosition in target - 1000..target + 8000 }
        logState("after seek")

        if (songs.size > 1) {
            val next = songs[1].mediaMetadata.title.toString()
            onMain { browser.seekToNext() }
            waitFor("$next after skipping") { browser.isPlaying && browser.currentMediaItemIndex == 1 && currentTitle() == next }
        } else {
            Log.w(TAG, "only one song: not skipping")
        }
    }

    // The song that plays goes on, both ways.
    private fun shuffle() {
        val title = onMain { currentTitle() }
        for (icon in listOf(CommandButton.ICON_SHUFFLE_ON, CommandButton.ICON_SHUFFLE_OFF)) {
            val reply = await(onMain { browser.sendCustomCommand(LibraryCallback.SHUFFLE, Bundle.EMPTY) })
            assertEquals("shuffle", SessionResult.RESULT_SUCCESS, reply.resultCode)
            waitFor("the shuffle button") { browser.mediaButtonPreferences.any { it.icon == icon } }
            waitFor("$title to play on") { browser.isPlaying && currentTitle() == title }
        }
        logState("shuffled and back")
    }

    private fun search(query: String) {
        val answer = await(onMain { browser.search(query, null) })
        assertEquals("search", LibraryResult.RESULT_SUCCESS, answer.resultCode)
        val found = value(onMain { browser.getSearchResult(query, 0, 50, null) })
        Log.i(TAG, "search '$query': ${found.size} results")
        found.forEach { log("    ", it) }
        assertTrue("nothing found for $query", found.isNotEmpty())
    }

    private fun radio(stations: List<MediaItem>) {
        val station = stations.firstOrNull()
        if (station != null) {
            play(station)
        } else {
            // A young library may offer none yet.
            Log.w(TAG, "no radio stations: starting the radio of the current song")
            val reply = await(onMain { browser.sendCustomCommand(LibraryCallback.RADIO, Bundle.EMPTY) })
            assertEquals(SessionResult.RESULT_SUCCESS, reply.resultCode)
        }
        waitFor("the radio to play", PLAY_MS) {
            Fjolka.controller(app).context.startsWith("radio:") && browser.isPlaying
        }
        logState("radio")
    }

    private fun like() {
        // Liking toggles: start from a song that isn't liked.
        if (onMain { liked() }) toggleLike(expect = false)
        toggleLike(expect = true)
    }

    private fun toggleLike(expect: Boolean) {
        val reply = await(onMain { browser.sendCustomCommand(LibraryCallback.LIKE, Bundle.EMPTY) })
        assertEquals("like", SessionResult.RESULT_SUCCESS, reply.resultCode)
        // The reply comes before the server has answered.
        waitFor("the song to be ${if (expect) "liked" else "not liked"}") { liked() == expect }
    }

    private fun liked() = browser.mediaButtonPreferences.any { it.icon == CommandButton.ICON_HEART_FILLED }

    private fun currentTitle() = browser.currentMediaItem?.mediaMetadata?.title?.toString()

    private fun play(item: MediaItem) = onMain {
        browser.setMediaItem(MediaItem.Builder().setMediaId(item.mediaId).build())
        browser.prepare()
        browser.play()
    }

    private fun children(id: String): List<MediaItem> = value(onMain { browser.getChildren(id, 0, 500, null) })

    private fun <T : Any> value(future: ListenableFuture<LibraryResult<T>>): T {
        val result = await(future)
        assertEquals("${result.sessionError?.message}", LibraryResult.RESULT_SUCCESS, result.resultCode)
        return result.value!!
    }

    private fun <T> await(future: ListenableFuture<T>): T = future.get(TIMEOUT_MS, TimeUnit.MILLISECONDS)

    // The browser and the controller belong to the main thread.
    private fun <T> onMain(action: () -> T): T {
        var result: Result<T>? = null
        instrumentation.runOnMainSync { result = runCatching(action) }
        return result!!.getOrThrow()
    }

    private fun waitFor(what: String, timeoutMs: Long = TIMEOUT_MS, condition: () -> Boolean) {
        val end = SystemClock.elapsedRealtime() + timeoutMs
        while (!onMain(condition)) {
            if (SystemClock.elapsedRealtime() > end) {
                logState("timeout")
                throw AssertionError("timed out waiting for $what")
            }
            SystemClock.sleep(200)
        }
    }

    private fun log(indent: String, item: MediaItem) {
        val data = item.mediaMetadata
        Log.i(
            TAG,
            "$indent${data.title} | ${data.subtitle} | ${item.mediaId} | playable=${data.isPlayable} " +
                "browsable=${data.isBrowsable} | ${data.artworkUri}",
        )
    }

    private fun logState(label: String) = onMain {
        val state = mapOf(Player.STATE_IDLE to "idle", Player.STATE_BUFFERING to "buffering", Player.STATE_READY to "ready")
        Log.i(
            TAG,
            "$label: ${state[browser.playbackState] ?: "ended"} playWhenReady=${browser.playWhenReady} " +
                "'${currentTitle()}' ${browser.currentMediaItemIndex + 1}/${browser.mediaItemCount} " +
                "at ${browser.currentPosition}/${browser.duration} ms context=${Fjolka.controller(app).context} " +
                "error=${browser.playerError?.errorCodeName}",
        )
    }

    private companion object {
        const val TAG = "CarLibraryTest"
        const val TIMEOUT_MS = 60_000L
        const val PLAY_MS = 20_000L
    }
}
