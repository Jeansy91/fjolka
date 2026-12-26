package io.github.jeansy91.fjolka

import androidx.media3.common.Player
import io.github.jeansy91.fjolka.bridge.PageMessage
import io.github.jeansy91.fjolka.service.BrowseTree
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import java.util.concurrent.TimeUnit

/** Playing, the car and the play reports with songs on the phone. */
@RunWith(RobolectricTestRunner::class)
class OfflinePlayerTest {
    @get:Rule
    val app = Harness()

    private val controller get() = app.controller

    private fun keep(vararg ids: Long) {
        app.playlist(5, *ids.map(::song).toTypedArray())
        app.signedIn()
        app.keep("playlist", 5)
        app.load()
    }

    private fun offline() {
        app.say(JSONObject().put("type", "downloadSettings").put("offline", true))
        app.settle()
    }

    private fun errors() = app.messages.filter { it.getString("type") == "error" }.map { it.getString("code") }
    private fun schemes() = controller.entries.map { it.url.substringBefore(':') }
    private fun renewed() {
        shadowOf(android.os.Looper.getMainLooper()).idleFor(1, TimeUnit.SECONDS)
    }

    @Test
    fun aDownloadedSongPlaysFromThePhone() {
        keep(1)
        app.queue(listOf(1, 2), play = true)
        val entry = controller.current!!
        assertTrue(entry.local)
        assertTrue(entry.url.startsWith("file:"))
        assertEquals(listOf("file", "http"), schemes())
        app.await("ready") { controller.player.playbackState == Player.STATE_READY || controller.currentIndex == 1 }
        app.command("seek") { put("position", 1) }
    }

    @Test
    fun theOtherEntriesFollowTheDownloads() {
        app.playlist(5, song(1), song(2))
        app.signedIn()
        app.queue(listOf(1, 2))
        val current = controller.player.currentMediaItem
        app.keep("playlist", 5)
        app.load()
        renewed()
        assertEquals(listOf("http", "file"), schemes())
        assertEquals(current, controller.player.currentMediaItem)
        app.keep("playlist", 5, on = false)
        renewed()
        assertEquals(listOf("http", "http"), schemes())
    }

    @Test
    fun offlineTheNextSongOnThePhonePlays() {
        keep(3)
        offline()
        app.queue(listOf(1, 2, 3), listenedMs = 0)
        app.command("play")
        app.await("the song on the phone") { controller.currentIndex == 2 }
        assertTrue(controller.player.playWhenReady)
        assertTrue(errors().isEmpty())
        assertTrue(app.reports().isEmpty())
    }

    @Test
    fun aStreamThatFailsGivesWayToTheNextSongOnThePhone() {
        keep(2)
        app.streamStatus = { 503 }
        app.queue(listOf(1, 2))
        app.command("play")
        app.await("the song on the phone") { controller.currentIndex == 1 }
        assertTrue(errors().isEmpty())
    }

    @Test
    fun withNothingLeftOnThePhoneItHalts() {
        keep(1)
        app.streamStatus = { 503 }
        app.queue(listOf(1, 2, 3), index = 1)
        app.command("play")
        app.await("the halt") { errors() == listOf("offline") }
        assertEquals(1, controller.currentIndex)
    }

    @Test
    fun aBrokenFileIsStreamedAndLoadedAgain() {
        keep(1)
        app.store.file(1)!!.writeText("rubbish")
        app.queue(listOf(1))
        app.command("play")
        app.await("the stream") { controller.current?.local == false && controller.player.playbackState != Player.STATE_IDLE }
        assertNull(app.store.file(1))
        app.settle()
        assertEquals(1, app.item("playlist").getInt("songs"))
        assertEquals(0, app.item("playlist").getInt("done"))
        assertTrue(errors().isEmpty())
    }

    @Test
    fun aMissingFileIsNoticed() {
        keep(1)
        app.store.file(1)!!.delete()
        app.queue(listOf(1))
        assertFalse(controller.current!!.local)
        assertTrue(app.onPhone().isEmpty())
    }

    @Test
    fun theCarShowsAndPlaysTheDownloadsOffline() {
        app.answers["/api/mixes"] = """{"items":[{"id":2,"kind":"discovery","position":0}]}"""
        app.answers["/api/mixes/2"] =
            """{"id":2,"kind":"discovery","position":0,"tracks":[{"track":${song(1)}}]}"""
        keep(1, 2)
        offline()
        val tree = BrowseTree(app.context, Fjolka.carApi(app.context)) { 1 }
        val before = app.seen.size
        assertEquals(listOf("liked", "playlist/5"), tree.children("playlists").map { it.mediaId })
        assertEquals(3, tree.children("playlist/5").size)
        assertTrue(tree.children("discover").isEmpty())
        // Nothing on the phone is liked.
        assertTrue(tree.children("home").none { it.mediaId.startsWith("liked") })
        assertTrue(tree.children("home").none { it.mediaId.startsWith("radio/") })
        // The newest downloads and, without the stations, the artists on the phone.
        val albums = tree.children("albums").map { it.mediaId }
        assertTrue(albums.any { it.startsWith("album/") })
        val artist = albums.first { it.startsWith("albums/artist/") }
        assertTrue(tree.children(artist).isNotEmpty())
        // No mix is downloaded: the newest collection, shuffled.
        assertEquals(listOf(1L, 2L), tree.discoveryMix()!!.tracks.map { it.id }.sorted())
        // None of this asked the server.
        assertEquals(before, app.seen.size)
        app.keep("mix", 2)
        app.load()
        assertEquals("mix:2", tree.discoveryMix()!!.source.context)
        // Discover holds the downloaded themes, Start the mix.
        app.answers["/api/themes/4"] = """{"id":4,"kind":"genre","name":"Jazz","tracks":[{"track":${song(1)}}]}"""
        app.keep("theme", 4)
        app.load()
        assertEquals(listOf("theme/4"), tree.children("discover").map { it.mediaId })
        assertTrue(tree.children("home").any { it.mediaId == "mix/2" })
    }

    @Test
    fun theCarDoesNotWaitTwice() {
        keep(1)
        app.server.close()
        val tree = BrowseTree(app.context, Fjolka.carApi(app.context)) { 1 }
        assertEquals(listOf("liked", "playlist/5"), tree.children("playlists").map { it.mediaId })
        app.await("offline") { Fjolka.reach(app.context).offline }
        assertEquals(1, tree.results("song").count { it.mediaId.startsWith("search/") })
    }

    private fun report(body: JSONObject) = app.say(JSONObject().put("type", "report").put("body", body))

    @Test
    fun thePagesReportsAreSentLater() {
        app.hello()
        val body = JSONObject().put("trackId", 1).put("startedAt", "2026-12-24T10:00:00.000Z").put("playedMs", 5000)
            .put("durationMs", 9000).put("skipped", true).put("context", "album:3")
        app.status = 503
        report(JSONObject(body.toString()).put("extra", "no"))
        controller.outbox.drain()
        assertEquals(1, controller.outbox.pending().size)
        app.status = 200
        controller.outbox.flush()
        val sent = app.reports().last()
        assertFalse(sent.has("extra"))
        assertEquals(1, sent.getLong("trackId"))
        assertTrue(controller.outbox.pending().isEmpty())
    }

    @Test
    fun rubbishIsNoMessage() {
        val good = """"startedAt":"2026-12-24T10:00:00Z","playedMs":1,"durationMs":1"""
        listOf(
            """{"type":"download","kind":"radio","id":1,"on":true}""", """{"type":"download","kind":"album","id":0,"on":true}""",
            """{"type":"download","kind":"liked","id":2,"on":true}""", """{"type":"download","kind":"album","id":1}""",
            """{"type":"downloads","action":"format"}""", """{"type":"report"}""", """{"type":"report","body":{}}""",
            """{"type":"report","body":{"trackId":"x",$good}}""", """{"type":"report","body":{"trackId":-1,$good}}""",
            """{"type":"report","body":{"trackId":1,"startedAt":"yesterday","playedMs":1,"durationMs":1}}""",
            """{"type":"report","body":{"trackId":1,$good,"context":"${"x".repeat(201)}"}}""",
            """{"type":"report","body":{"trackId":1,$good,"junk":"${"x".repeat(3000)}"}}""",
        ).forEach { assertNull(it, PageMessage.parse(it)) }
        assertTrue(PageMessage.parse("""{"type":"check"}""") is PageMessage.Check)
        val settings = PageMessage.parse("""{"type":"downloadSettings","quality":"huge","wifiOnly":"yes"}""")
        assertEquals(PageMessage.DownloadSettings(null, null, null), settings)
    }
}
