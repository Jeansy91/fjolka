@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka

import androidx.media3.common.MediaItem
import androidx.media3.session.LibraryResult
import androidx.media3.session.MediaBrowser
import org.junit.Assert.assertNotEquals
import androidx.media3.session.SessionResult
import androidx.media3.session.CommandButton
import androidx.media3.session.MediaConstants
import androidx.media3.session.SessionError
import com.google.common.util.concurrent.ListenableFuture
import io.github.jeansy91.fjolka.service.LibraryCallback
import io.github.jeansy91.fjolka.service.PlaybackService
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.android.controller.ServiceController

/** A real MediaBrowser talking to the service, as Android Auto does. */
@RunWith(RobolectricTestRunner::class)
class LibraryTest {
    @get:Rule
    val app = Harness()

    private lateinit var service: ServiceController<PlaybackService>
    private lateinit var browser: MediaBrowser

    @Before
    fun connect() {
        val tracks = Harness.tracks(11, 12, 13)
        app.answers["/api/playlists"] = """{"items":[{"id":3,"name":"Road","own":true,"albums":[]}]}"""
        app.answers["/api/playlists/shared"] = """{"items":[]}"""
        app.answers["/api/playlists/3"] = """{"id":3,"tracks":$tracks}"""
        app.answers["/api/search"] = """{"artists":[],"albums":[],"tracks":$tracks}"""
        service = Robolectric.buildService(PlaybackService::class.java).create()
        val session = service.get().onGetSession(
            androidx.media3.session.MediaSession.ControllerInfo.createTestOnlyControllerInfo(app.context.packageName, 0, 0, 0, 0, true, android.os.Bundle.EMPTY, false),
        )!!
        browser = get(MediaBrowser.Builder(app.context, session.token).buildAsync())
    }

    @After
    fun disconnect() {
        browser.release()
        app.idle()
        service.destroy()
        app.idle()
    }

    private fun <T> get(future: ListenableFuture<T>): T {
        app.await("a future") { future.isDone }
        return future.get()
    }

    private fun children(id: String): LibraryResult<com.google.common.collect.ImmutableList<MediaItem>> =
        get(browser.getChildren(id, 0, Int.MAX_VALUE, null))

    private fun ids(id: String) = children(id).value!!.map { it.mediaId }

    @Test
    fun browseTree() {
        assertEquals(listOf("home", "playlists", "radios", "albums"), ids("root"))
        assertEquals(listOf("liked", "playlist/3"), ids("playlists"))
        assertEquals(
            listOf(
                "playlist/3/play", "playlist/3/shuffle",
                "playlist/3/track/11/0", "playlist/3/track/12/1", "playlist/3/track/13/2",
            ),
            ids("playlist/3"),
        )
        assertEquals(listOf("playlist/3/track/11/0"), get(browser.getChildren("playlist/3", 2, 1, null)).value!!.map { it.mediaId })
    }

    // A play in the history; without `from`, as an older server sends it.
    private fun play(trackId: Long, from: String?, albumId: Long = 3, artistId: Long = 7): org.json.JSONObject {
        val track = Harness.track(trackId)
        track.getJSONObject("album").put("id", albumId)
        track.getJSONObject("artist").put("id", artistId)
        val play = org.json.JSONObject().put("track", track).put("startedAt", "2026-12-24T10:00:00Z")
        return if (from == null) play else play.put("context", from)
    }

    private fun history(vararg plays: org.json.JSONObject) {
        app.answers["/api/plays"] = org.json.JSONObject().put("items", org.json.JSONArray(plays.toList())).toString()
    }

    private fun groups(id: String) = children(id).value!!.map {
        it.mediaMetadata.extras!!.getString(MediaConstants.EXTRAS_KEY_CONTENT_STYLE_GROUP_TITLE) to it.mediaId
    }

    private fun mixes() {
        app.answers["/api/mixes"] = """{"items":[{"id":2,"kind":"daily","position":0,"artists":[],"albums":[]}]}"""
        app.answers["/api/themes"] = """{"forYou":[{"id":4,"name":"Jazz","albums":[]}],"mine":[]}"""
    }

    @Test
    fun theStartPageShowsWhatWasPlayedNewestFirstAndOnce() {
        mixes()
        app.answers["/api/artists/99"] = """{"id":99,"name":"Seed","coverRev":0}"""
        history(
            play(11, "playlist:3"), play(12, "playlist:3"),
            play(13, "playlist:8"), // deleted
            play(14, "search", albumId = 5), play(15, null, albumId = 5), // both stand for the album
            play(16, "mix:2"), play(17, "mix:77"), // that mix is gone
            play(18, "radio:artist:99"), play(19, "radio:artist:98"), // that artist too
            play(20, "liked"), play(21, "theme:4"), play(22, "artist:7"),
        )
        assertEquals(
            listOf(
                "Recently played" to "playlist/3/play", "Recently played" to "album/5/play", "Recently played" to "mix/2",
                "Recently played" to "radio/artist/99", "Recently played" to "liked/play", "Recently played" to "theme/4",
            ),
            groups("home"),
        )
    }

    @Test
    fun withoutHistoryOrWithAFailingRequestTheStartPageStillWorks() {
        mixes()
        history()
        assertEquals(listOf("mix/2", "theme/4"), ids("home"))
        app.answers.remove("/api/plays")
        app.answers.remove("/api/mixes")
        assertEquals(listOf("theme/4"), ids("home"))
    }

    @Test
    fun aRecentListPlaysFromItsStart() {
        browser.setMediaItem(MediaItem.Builder().setMediaId("playlist/3/play").build())
        app.await("the queue") { app.controller.context == "playlist:3" }
        assertEquals(listOf(11L, 12L, 13L), app.controller.entries.map { it.track.id })
        assertEquals(0, app.controller.currentIndex)
    }

    @Test
    fun aLongListShowsAHundredSongsButPlaysAll() {
        app.answers["/api/playlists/3"] = """{"id":3,"tracks":${Harness.tracks(*LongArray(150) { it + 1L })}}"""
        assertEquals(102, ids("playlist/3").size)
        browser.setMediaItem(MediaItem.Builder().setMediaId("playlist/3/play").build())
        app.await("the queue") { app.controller.entries.size == 150 }
    }

    @Test
    fun tappingASongPlaysItsListAndThePageLearnsOfIt() {
        app.hello()
        app.queue(listOf(1), listenedMs = 5000)
        app.messages.clear()
        browser.setMediaItem(MediaItem.Builder().setMediaId("playlist/3/track/12/1").build())
        browser.prepare()
        app.await("the queue") { app.controller.context == "playlist:3" }
        app.await { app.states().any { it.has("queue") } }
        assertEquals(listOf(11L, 12L, 13L), app.controller.entries.map { it.track.id })
        assertEquals(1, app.controller.currentIndex)
        val queue = app.states().last { it.has("queue") }.getJSONObject("queue")
        assertEquals("playlist:3", queue.getString("context"))
        assertEquals(3, queue.getJSONArray("tracks").length())
        // The play that was replaced is reported by the app, not the page.
        assertEquals(1, app.reports().first().getLong("trackId"))
        app.await { browser.mediaItemCount == 3 }
    }

    @Test
    fun aSpokenRequestSearches() {
        browser.setMediaItem(
            MediaItem.Builder().setRequestMetadata(MediaItem.RequestMetadata.Builder().setSearchQuery("song").build()).build(),
        )
        app.await("the queue") { app.controller.entries.size == 3 }
        assertEquals("search", app.controller.context)
    }

    @Test
    fun signedOutSaysWhatToDo() {
        app.status = 401
        assertEquals(SessionError.ERROR_SESSION_AUTHENTICATION_EXPIRED, children("playlists").resultCode)
        app.status = 200
        app.prefs.origin = null
        assertEquals(SessionError.ERROR_SESSION_SETUP_REQUIRED, children("root").resultCode)
    }

    @Test
    fun likeAndRadioAreOffered() {
        app.await { browser.availableSessionCommands.contains(LibraryCallback.LIKE) }
        assertTrue(browser.availableSessionCommands.contains(LibraryCallback.DISLIKE))
        assertTrue(browser.availableSessionCommands.contains(LibraryCallback.RADIO))
    }

    @Test
    fun theCarDislikesAndGoesOn() {
        app.hello()
        app.queue(listOf(1, 2))
        app.await("the buttons") { browser.mediaButtonPreferences.size == 4 }
        // The system draws these for the car and the notification.
        assertTrue(browser.mediaButtonPreferences.all { it.iconResId != 0 })
        val reply = get(browser.sendCustomCommand(LibraryCallback.DISLIKE, android.os.Bundle.EMPTY))
        assertEquals(SessionResult.RESULT_SUCCESS, reply.resultCode)
        app.await("the next song") { app.controller.currentIndex == 1 }
        assertTrue(app.seen.any { it.method == "PUT" && it.path == "/api/dislikes/1" })
        app.controller.skipTo(0)
        app.await("the button") { browser.mediaButtonPreferences[1].icon == CommandButton.ICON_THUMB_DOWN_FILLED }
    }

    private fun shuffle() {
        val reply = get(browser.sendCustomCommand(LibraryCallback.SHUFFLE, android.os.Bundle.EMPTY))
        assertEquals(SessionResult.RESULT_SUCCESS, reply.resultCode)
    }

    private fun queued() = app.controller.entries.map { it.track.id }

    private fun buttons() = browser.mediaButtonPreferences.map { it.sessionCommand!!.customAction.substringAfterLast('.') }

    private fun longList() {
        app.answers["/api/playlists/3"] = """{"id":3,"tracks":${Harness.tracks(*LongArray(30) { it + 1L })}}"""
    }

    @Test
    fun shuffleMixesWhatComesAndGoesBack() {
        longList()
        app.hello()
        browser.setMediaItem(MediaItem.Builder().setMediaId("playlist/3/track/5/4").build())
        app.await("the queue") { app.controller.entries.size == 30 && browser.mediaButtonPreferences.size == 4 }
        assertEquals(listOf("LIKE", "DISLIKE", "SHUFFLE", "RADIO"), buttons())
        val playing = app.controller.current!!.key
        shuffle()
        assertEquals((1L..5L).toList(), queued().take(5))
        assertNotEquals((1L..30L).toList(), queued())
        assertEquals((1L..30L).toList(), queued().sorted())
        assertEquals(playing, app.controller.current!!.key)
        assertEquals(30, app.state().getJSONObject("queue").getJSONArray("original").length())
        app.await("the button") { browser.mediaButtonPreferences[2].icon == CommandButton.ICON_SHUFFLE_ON }
        // It is kept on disk.
        app.restart()
        assertEquals(true, app.controller.shuffled)
        app.controller.toggleShuffle()
        assertEquals((1L..30L).toList(), queued())
        assertEquals(4, app.controller.currentIndex)
        // A page that opens now learns that nothing is shuffled.
        app.messages.clear()
        app.hello()
        assertEquals(true, app.states().first().getJSONObject("queue").isNull("original"))
    }

    @Test
    fun theShuffleRowCanBeSwitchedOff() {
        longList()
        browser.setMediaItem(MediaItem.Builder().setMediaId("playlist/3/shuffle").build())
        app.await("the queue") { app.controller.entries.size == 30 && app.controller.shuffled }
        val first = app.controller.current!!.track.id
        app.controller.toggleShuffle()
        assertEquals((1L..30L).toList(), queued())
        assertEquals(first, app.controller.current!!.track.id)
    }

    @Test
    fun aRadioHasNoShuffle() {
        app.hello()
        app.queue(listOf(1, 2, 3), radio = org.json.JSONObject().put("kind", "track").put("id", 1).put("label", "x"))
        app.await("the buttons") { browser.mediaItemCount == 3 }
        app.idle()
        assertEquals(listOf("LIKE", "DISLIKE", "RADIO"), buttons())
        app.controller.toggleShuffle()
        assertEquals(listOf(1L, 2L, 3L), queued())
    }

    private fun discovery() {
        app.answers["/api/mixes"] = """{"items":[{"id":2,"kind":"discovery","position":0}]}"""
        app.answers["/api/mixes/2"] = """{"id":2,"tracks":[{"track":${Harness.track(21)}},{"track":${Harness.track(22)}}]}"""
    }

    @Test
    fun playWithNothingStoredStartsTheDiscoveryMix() {
        discovery()
        browser.play()
        app.await("the mix") { app.controller.player.playWhenReady && queued() == listOf(21L, 22L) }
    }

    @Test
    fun aSearchForNothingWithNothingStoredStartsTheDiscoveryMix() {
        discovery()
        browser.setMediaItem(
            MediaItem.Builder()
                .setRequestMetadata(MediaItem.RequestMetadata.Builder().setSearchQuery("").build())
                .build(),
        )
        app.await("the mix") { queued() == listOf(21L, 22L) }
    }

    // A headset or the car's button when the app wasn't running: MediaButtonReceiver starts the service with it.
    @Test
    fun thePlayButtonWithNothingStoredStartsTheDiscoveryMixInTheForeground() {
        discovery()
        val intent = android.content.Intent(android.content.Intent.ACTION_MEDIA_BUTTON)
            .setClass(app.context, PlaybackService::class.java)
            .putExtra(
                android.content.Intent.EXTRA_KEY_EVENT,
                android.view.KeyEvent(android.view.KeyEvent.ACTION_DOWN, android.view.KeyEvent.KEYCODE_MEDIA_PLAY),
            )
        service.get().onStartCommand(intent, 0, 1)
        app.await("the mix") { app.controller.player.playWhenReady && queued() == listOf(21L, 22L) }
        assertNotEquals(0, org.robolectric.Shadows.shadowOf(service.get()).lastForegroundNotificationId)
    }
}
