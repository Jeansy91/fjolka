package io.github.jeansy91.fjolka

import androidx.media3.common.Player
import io.github.jeansy91.fjolka.bridge.PageMessage
import io.github.jeansy91.fjolka.player.SessionPlayer
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner

/** The page's messages and who reports which play. */
@RunWith(RobolectricTestRunner::class)
class BridgeTest {
    @get:Rule
    val app = Harness()

    private val controller get() = app.controller
    private fun keys(state: JSONObject) = state.getJSONObject("queue").getJSONArray("keys").toString()

    @Test
    fun malformedMessagesAreIgnored() {
        listOf(
            null, "", "nonsense", "[]", "{}", """{"type":"queue"}""", """{"type":"queue","seq":1,"tracks":[],"keys":[],"index":0}""",
            """{"type":"queue","seq":1,"tracks":[{"id":1}],"keys":[1],"index":0}""", """{"type":"jump","seq":1,"key":"x"}""",
            """{"type":"seek","seq":1,"position":"NaN"}""", """{"type":"theme","background":"red","dark":true}""",
            """{"type":"hello","userId":-1}""", """{"type":"play"}""",
            """{"type":"rated","id":1,"liked":true}""", """{"type":"rated","id":1,"liked":true,"disliked":true}""", "[".repeat(100_000),
        ).forEach { controller.onPageMessage(it, app.page) }
        app.idle()
        assertTrue(app.messages.isEmpty())
        assertTrue(controller.entries.isEmpty())
    }

    @Test
    fun theThemeNameIsOptional() {
        fun parse(extra: String) = PageMessage.parse("""{"type":"theme","background":"#102030","dark":true$extra}""")
        assertEquals(PageMessage.Theme("#102030", true, "glut"), parse(""","name":"glut""""))
        assertEquals(PageMessage.Theme("#102030", true, null), parse(""))
        assertEquals(PageMessage.Theme("#102030", true, null), parse(""","name":"sepia""""))
        assertEquals(PageMessage.Theme("#102030", true, null), parse(""","name":1"""))
    }

    @Test
    fun theThemeNameIsStored() {
        fun theme() = JSONObject().put("type", "theme").put("background", "#102030").put("dark", true)
        app.say(theme())
        assertNull(app.prefs.themeName)
        app.say(theme().put("name", "fjord"))
        assertEquals("fjord", app.prefs.themeName)
        // An older server says none.
        app.say(theme())
        assertEquals("fjord", app.prefs.themeName)
    }

    @Test
    fun helloIsAnsweredAtOnce() {
        app.hello()
        val first = app.states().first()
        assertTrue(first.isNull("key"))
        assertEquals(0, first.getInt("ack"))
    }

    @Test
    fun commandsAreAcknowledgedAndHelloStartsOver() {
        app.hello()
        app.queue(listOf(1, 2, 3), position = 12.0, listenedMs = 4000)
        var state = app.state()
        assertEquals(1, state.getInt("ack"))
        assertEquals(1, state.getLong("key"))
        assertEquals(12.0, state.getDouble("position"), 0.01)
        assertEquals(200.0, state.getDouble("duration"), 0.01)
        assertEquals(4000, state.getLong("listenedMs"))
        assertEquals("2026-12-24T10:00:00.000Z", state.getString("startedAt"))
        assertFalse(state.getBoolean("playing"))
        assertFalse(state.has("queue"))
        app.messages.clear()
        app.hello()
        state = app.states().first()
        assertEquals(0, state.getInt("ack"))
        assertEquals("[1,2,3]", keys(state))
        app.command("pause")
        assertEquals(2, app.state().getInt("ack"))
    }

    @Test
    fun anEditDoesNotInterruptTheCurrentSong() {
        app.hello()
        app.queue(listOf(1, 2, 3), index = 1, position = 7.0, listenedMs = 3000)
        val playing = controller.player.currentMediaItem
        var transitions = 0
        controller.player.addListener(object : Player.Listener {
            override fun onPositionDiscontinuity(old: Player.PositionInfo, new: Player.PositionInfo, reason: Int) {
                if (old.positionMs != new.positionMs) transitions++
            }
        })
        app.queue(listOf(4, 1, 2, 5), keys = listOf(4, 1, 2, 5), index = 2, listenedMs = null)
        assertSame(playing, controller.player.currentMediaItem)
        assertEquals(2, controller.currentIndex)
        assertEquals(4, controller.player.mediaItemCount)
        assertEquals(listOf(4L, 1L, 2L, 5L), controller.entries.map { it.key })
        assertEquals(listOf("track/4", "track/1", "track/2", "track/5"), List(4) { controller.player.getMediaItemAt(it).mediaId })
        assertEquals(7000, controller.positionMs)
        assertEquals(3000, app.state().getLong("listenedMs"))
        assertEquals(0, transitions)
        assertTrue(app.reports().isEmpty())
    }

    @Test
    fun thePageReportsWhatItChanges() {
        app.hello()
        app.queue(listOf(1, 2), listenedMs = 5000)
        app.command("jump") {
            put("key", 2); put("position", 0); put("play", false); put("startedAt", "2026-12-24T11:00:00.000Z"); put("listenedMs", 0)
        }
        assertEquals(2, app.state().getLong("key"))
        // The same song again: only the position and the play so far are taken over.
        app.command("jump") {
            put("key", 2); put("position", 9); put("play", false); put("startedAt", "2026-12-24T11:00:00.000Z"); put("listenedMs", 6000)
        }
        assertEquals(9.0, app.state().getDouble("position"), 0.01)
        assertEquals(6000, app.state().getLong("listenedMs"))
        app.queue(listOf(8, 9), listenedMs = 0)
        app.command("stop") { put("forget", false) }
        assertTrue(app.state().isNull("key"))
        assertTrue(app.reports().isEmpty())
    }

    @Test
    fun theAppReportsWhatTheSessionChanges() {
        app.hello()
        app.queue(listOf(1, 2), listenedMs = 5000)
        // The lock screen's "next".
        SessionPlayer(controller).seekToNext()
        val report = app.reports().single()
        assertEquals(1, report.getLong("trackId"))
        assertEquals(5000, report.getLong("playedMs"))
        assertEquals("2026-12-24T10:00:00.000Z", report.getString("startedAt"))
        assertTrue(report.getBoolean("skipped"))
        assertEquals("album:1", report.getString("context"))
        assertEquals(2, app.state().getLong("key"))
        assertEquals("fjolka_session=secret", app.seen.single { it.path == "/api/plays" }.cookie)
    }

    @Test
    fun songsThatEndByThemselvesAreReportedAndTheLastOneStaysPaused() {
        app.hello()
        app.queue(listOf(1, 2), listenedMs = 4000, play = true)
        app.await("the queue to end") { !controller.player.playWhenReady && controller.currentIndex == 1 && app.reports().isNotEmpty() }
        app.await { !app.state().getBoolean("playing") }
        val report = app.reports().first()
        assertEquals(1, report.getLong("trackId"))
        assertFalse(report.getBoolean("skipped"))
        assertEquals(2, app.state().getLong("key"))
        assertEquals(0.0, app.state().getDouble("position"), 0.01)
    }

    @Test
    fun theQueueIsBackAfterTheProcessWasGone() {
        app.hello()
        app.queue(listOf(1, 2, 3), index = 2, position = 30.0, listenedMs = 8000)
        app.restart()
        app.messages.clear()
        app.hello()
        val state = app.states().first()
        assertEquals("[1,2,3]", keys(state))
        assertEquals(3, state.getLong("key"))
        assertEquals(30.0, state.getDouble("position"), 0.01)
        assertEquals(8000, state.getLong("listenedMs"))
        assertFalse(state.getBoolean("playing"))
        // Someone else signs in: it isn't theirs.
        app.messages.clear()
        app.hello(userId = 2)
        assertTrue(app.states().first().isNull("key"))
    }

    @Test
    fun reportsWaitForTheServer() {
        app.hello()
        app.queue(listOf(1, 2), listenedMs = 5000)
        app.status = 503
        controller.skipTo(1)
        assertEquals(1, app.reports().size)
        app.status = 200
        controller.outbox.flush()
        controller.outbox.flush()
        assertEquals(2, app.reports().size)
    }

    @Test
    fun aLiveTranscodeIsSeekedByAskingForItAnew() {
        app.hello(quality = "normal", transcode = true)
        app.queue(listOf(1, 2), listenedMs = 0)
        app.command("seek") { put("position", 42) }
        val entry = controller.current!!
        assertEquals("${app.origin}/api/tracks/1/stream?format=opus&bitrate=128&start=42.0", entry.url)
        assertEquals(42_000, controller.positionMs)
        assertEquals(42.0, app.state().getDouble("position"), 0.01)
        val session = SessionPlayer(controller)
        assertEquals(42_000, session.currentPosition)
        assertEquals(200_000, session.duration)
        assertTrue(session.isCurrentMediaItemSeekable)
        session.seekTo(60_000)
        app.idle()
        assertEquals(60_000, controller.current!!.offsetMs)
        // Once left, the song starts at its beginning again.
        session.seekToNext()
        app.idle()
        assertEquals(0, controller.entries[0].offsetMs)
        assertNull(controller.player.getMediaItemAt(0).localConfiguration!!.uri.getQueryParameter("start"))
    }

    private fun errors() = app.messages.filter { it.getString("type") == "error" }.map { it.getString("code") }

    @Test
    fun aStreamThatFailsIsTriedOnceAsTranscode() {
        app.streamStatus = { if (it.startsWith("/api/tracks/1/") && !it.contains("format=")) 404 else 200 }
        app.hello(transcode = true)
        app.queue(listOf(1, 2))
        app.command("play")
        app.await("the transcode") { controller.current?.forced == true && controller.player.playbackState == Player.STATE_READY || controller.currentIndex == 1 }
        assertTrue(app.seen.any { it.path.startsWith("/api/tracks/1/stream?format=opus&bitrate=320") })
        assertTrue(errors().isEmpty())
    }

    @Test
    fun aSongThatCantBePlayedIsSkipped() {
        app.streamStatus = { if (it.startsWith("/api/tracks/1/")) 422 else 200 }
        app.hello()
        app.queue(listOf(1, 2))
        app.command("play")
        app.await("the skip") { errors() == listOf("skipped") && controller.currentIndex == 1 }
    }

    @Test
    fun aLostSignInPausesWhereItIs() {
        app.streamStatus = { 401 }
        app.hello()
        app.queue(listOf(1, 2), position = 1.0)
        app.command("play")
        app.await("the error") { errors() == listOf("unauthorized") }
        assertEquals(0, controller.currentIndex)
        assertFalse(app.state().getBoolean("playing"))
        assertEquals(1.0, app.state().getDouble("position"), 0.01)
    }

    // Without a length ExoPlayer takes a stream for a live one: no position, no seek bar.
    @Test
    fun theSessionDoesNotShowATranscodeAsLive() {
        app.transcode = Harness.mp3()
        app.hello(quality = "normal", transcode = true)
        app.queue(listOf(1, 2))
        controller.prepare()
        val session = SessionPlayer(controller)
        fun loaded() = controller.player.playbackState == Player.STATE_READY && controller.player.isCurrentMediaItemLive
        fun check(position: Long) {
            assertFalse(session.isCurrentMediaItemLive)
            assertFalse(session.isCurrentMediaItemDynamic)
            assertEquals(200_000, session.duration)
            assertEquals(200_000, session.contentDuration)
            assertEquals(position, session.currentPosition)
            assertTrue(session.isCommandAvailable(Player.COMMAND_SEEK_IN_CURRENT_MEDIA_ITEM))
        }
        app.await("the live stream") { loaded() }
        check(0)
        session.seekTo(30_000)
        app.await("the stream from there") { controller.current?.offsetMs == 30_000L && loaded() }
        check(30_000)
    }

    @Test
    fun aRadioIsRefilledWithTwoSongsLeft() {
        app.answers["/api/radio"] = JSONObject().put("context", "radio:artist:7")
            .put("items", org.json.JSONArray().put(JSONObject().put("track", Harness.track(9)))).toString()
        val radio = JSONObject().put("kind", "artist").put("id", 7).put("label", "Artist")
        app.hello()
        app.queue(listOf(1, 2, 3, 4), radio = radio, context = "radio:artist:7")
        assertTrue(app.seen.none { it.path.startsWith("/api/radio") })
        app.messages.clear()
        controller.skipTo(1)
        app.await("the refill") { controller.entries.size == 5 }
        val request = app.seen.first { it.path.startsWith("/api/radio") }.path
        assertTrue(request, request.contains("seed=artist:7") && request.contains("after=4") && request.contains("exclude=1,2,3,4"))
        assertEquals(5, controller.entries.map { it.key }.toSet().size)
        app.await { app.states().any { it.has("queue") } }
    }

    private fun track(index: Int) = controller.entries[index].track

    private fun requests() = app.seen.filter { it.path.startsWith("/api/likes/") || it.path.startsWith("/api/dislikes/") }
        .map { "${it.method} ${it.path}" }

    @Test
    fun likeAndDislikeTakeEachOtherBack() {
        app.hello()
        app.queue(listOf(1, 2), keys = listOf(1, 2), context = "album:1")
        controller.toggleLike()
        app.await("the like") { track(0).liked }
        controller.toggleDislike()
        app.await("the dislike") { track(0).disliked }
        assertFalse(track(0).liked)
        app.await("the next song") { controller.currentIndex == 1 }
        controller.skipTo(0)
        controller.toggleLike()
        app.await("the like again") { track(0).liked }
        assertFalse(track(0).disliked)
        controller.toggleDislike()
        app.await("the dislike again") { track(0).disliked && controller.currentIndex == 1 }
        controller.skipTo(0)
        // Taking it back stays on the song.
        controller.toggleDislike()
        app.await("no dislike") { !track(0).disliked }
        app.idle()
        assertEquals(0, controller.currentIndex)
        assertFalse(track(0).liked)
        assertEquals(
            listOf("PUT /api/likes/1", "PUT /api/dislikes/1", "PUT /api/likes/1", "PUT /api/dislikes/1", "DELETE /api/dislikes/1"),
            requests(),
        )
    }

    @Test
    fun aDislikeSkipsOnceTheServerHasIt() {
        app.hello()
        app.queue(listOf(1, 2, 1), keys = listOf(1, 2, 3), listenedMs = 5000)
        app.messages.clear()
        controller.toggleDislike()
        assertEquals(0, controller.currentIndex)
        app.await("the next song") { controller.currentIndex == 1 }
        val report = app.reports().single()
        assertEquals(1, report.getLong("trackId"))
        assertTrue(report.getBoolean("skipped"))
        assertFalse(controller.player.playWhenReady)
        // An album keeps its songs.
        assertEquals(listOf(1L, 2L, 3L), controller.entries.map { it.key })
        assertTrue(track(2).disliked)
        val state = app.state()
        assertEquals(2, state.getLong("key"))
        assertTrue(state.getJSONObject("queue").getJSONArray("tracks").getJSONObject(0).getBoolean("disliked"))
    }

    @Test
    fun aDislikeWhilePlayingGoesOnPlaying() {
        app.hello()
        app.queue(listOf(1, 2), play = true)
        controller.toggleDislike()
        app.await("the next song") { controller.currentIndex == 1 }
        assertTrue(controller.player.playWhenReady)
    }

    @Test
    fun aSongThatWasLeftAlreadyIsNotSkippedAgain() {
        app.hello()
        app.queue(listOf(1, 2, 3))
        controller.toggleDislike()
        // Before the answer is handled.
        controller.skipTo(1)
        app.await("the dislike") { track(0).disliked }
        app.idle()
        assertEquals(1, controller.currentIndex)
    }

    @Test
    fun aDislikeOfTheLastSongPauses() {
        app.hello()
        app.queue(listOf(1, 2), index = 1, play = true)
        controller.toggleDislike()
        app.await("the pause") { track(1).disliked && !controller.player.playWhenReady }
        assertEquals(1, controller.currentIndex)
    }

    @Test
    fun aGeneratedQueueDropsLaterEntriesOfADislikedSong() {
        app.hello()
        listOf("mix:2", "theme:4", "radio:artist:7").forEachIndexed { n, context ->
            val keys = List(5) { n * 10L + it + 1 }
            app.queue(listOf(1, 2, 1, 3, 1), keys = keys, index = 2, context = context)
            controller.toggleDislike()
            app.await("the next song of $context") { controller.current?.track?.id == 3L }
            // The one before it was heard already and stays.
            assertEquals(listOf(keys[0], keys[1], keys[2], keys[3]), controller.entries.map { it.key })
            assertEquals(4, controller.player.mediaItemCount)
        }
    }

    @Test
    fun aRatingThatFailsChangesNothing() {
        app.hello()
        app.queue(listOf(1, 2, 1), keys = listOf(1, 2, 3), context = "mix:2")
        app.status = 503
        controller.toggleDislike()
        app.await("the request") { requests().size == 1 }
        controller.toggleLike()
        app.await("the other request") { requests().size == 2 }
        app.idle()
        assertFalse(track(0).disliked)
        assertFalse(track(0).liked)
        assertEquals(0, controller.currentIndex)
        assertEquals(3, controller.entries.size)
    }

    @Test
    fun whatThePageRatedIsTakenOverWithoutRequestOrSkip() {
        app.hello()
        app.queue(listOf(1, 2, 1), keys = listOf(1, 2, 3), context = "mix:2")
        app.messages.clear()
        app.say(JSONObject().put("type", "rated").put("id", 1).put("liked", false).put("disliked", true))
        assertTrue(track(0).disliked)
        assertTrue(track(2).disliked)
        assertFalse(track(1).disliked)
        assertEquals(0, controller.currentIndex)
        assertEquals(3, controller.entries.size)
        assertTrue(app.states().none { it.has("queue") })
        app.say(JSONObject().put("type", "rated").put("id", 1).put("liked", true).put("disliked", false))
        assertTrue(track(0).liked)
        assertFalse(track(0).disliked)
        assertTrue(requests().isEmpty())
        assertTrue(app.reports().isEmpty())
    }
}
