package io.github.jeansy91.fjolka

import mockwebserver3.MockResponse
import okio.Buffer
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
import java.io.File
import java.util.concurrent.TimeUnit

/** Keeping collections on the phone and comparing them with the server. */
@RunWith(RobolectricTestRunner::class)
class DownloadsTest {
    @get:Rule
    val app = Harness()

    private fun kept(vararg ids: Long) {
        app.album(3, *ids.map(::song).toTypedArray())
        app.signedIn()
        app.keep("album", 3)
        app.load()
    }

    private fun refresh() {
        app.say(JSONObject().put("type", "downloads").put("action", "refresh"))
        app.settle()
        app.load()
    }

    private fun messages(type: String) = app.messages.filter { it.getString("type") == type }

    @Test
    fun anAlbumEndsUpOnThePhone() {
        app.answers["/api/albums/3/cover"] = "picture"
        kept(1, 2)
        assertEquals(listOf(1L, 2L), app.onPhone())
        val item = app.item()
        assertEquals("Album", item.getString("title"))
        assertEquals("Artist", item.getString("subtitle"))
        assertEquals(2, item.getInt("songs"))
        assertEquals(2, item.getInt("done"))
        assertEquals(0, item.getInt("failed"))
        assertTrue(item.getLong("bytes") > 0)
        assertEquals(3, item.getJSONArray("albums").getJSONObject(0).getLong("id"))
        assertEquals("idle", app.overview().getString("status"))
        assertEquals("max", app.overview().getString("quality"))
        assertTrue(app.overview().isNull("reason"))
        assertTrue(app.store.cover(3, 2)!!.isFile)
        assertTrue(app.jobs.planned.isNotEmpty())
        // The page learns of the songs: all after hello, changes later.
        assertEquals(0, messages("downloadedSongs").first().getJSONArray("all").length())
        val added = messages("downloadedSongs").drop(1).flatMap { m -> m.getJSONArray("added").let { a -> List(a.length()) { a.getLong(it) } } }
        assertEquals(listOf(1L, 2L), added.sorted())
        shadowOf(android.os.Looper.getMainLooper()).idleFor(2, TimeUnit.SECONDS)
        app.settle()
        assertTrue(messages("downloads").isNotEmpty())
    }

    @Test
    fun aSongOfTwoCollectionsIsStoredOnceAndGoesWithTheLast() {
        kept(1, 2)
        app.playlist(5, song(2), song(3))
        app.keep("playlist", 5)
        app.load()
        assertEquals(listOf(1L, 2L, 3L), app.onPhone())
        assertEquals(3, app.streams().size)
        app.keep("album", 3, on = false)
        assertEquals(listOf(2L, 3L), app.onPhone())
        app.keep("playlist", 5, on = false)
        assertTrue(app.onPhone().isEmpty())
        assertEquals(0, app.store.audioDir(app.store.owner).list()!!.size)
    }

    @Test
    fun aRefreshFollowsTheServer() {
        kept(1, 2)
        val before = app.store.file(2)!!
        // Song 1 left, 3 came and 2 was replaced by a better file.
        app.album(3, song(2).put("format", "flac"), song(3))
        app.say(JSONObject().put("type", "downloads").put("action", "refresh"))
        app.settle()
        // Until the new file is there the old one plays.
        assertEquals(before, app.store.file(2))
        assertNull(app.store.file(1))
        assertEquals(0, app.item().getInt("done"))
        app.load()
        assertEquals(listOf(2L, 3L), app.onPhone())
        assertFalse(before.exists())
        assertEquals(2, app.item().getInt("done"))
    }

    @Test
    fun aCollectionThatIsGoneIsKept() {
        kept(1, 2)
        app.answers.remove("/api/albums/3")
        refresh()
        assertTrue(app.item().getBoolean("gone"))
        assertEquals(listOf(1L, 2L), app.onPhone())
    }

    @Test
    fun aLostSignInDeletesNothing() {
        kept(1, 2)
        app.handler = { if (it.path.startsWith("/api/albums") || it.path == "/api/auth/status") answer(401) else null }
        refresh()
        assertEquals("unauthorized", app.overview().getString("reason"))
        assertEquals(listOf(1L, 2L), app.onPhone())
        assertFalse(app.item().getBoolean("gone"))
    }

    @Test
    fun aFailedOrStrangeAnswerDeletesNothing() {
        kept(1, 2)
        for (bad in listOf(
            answer(500), answer(200, "<html>sign in to the hotel</html>"), answer(200, "{}"),
            answer(200, """{"id":3,"title":"Album","artist":{},"tracks":[{"id":1}]}"""),
            answer(200, """{"id":4,"title":"Other","artist":{},"tracks":[]}"""),
        )) {
            app.handler = { if (it.path == "/api/albums/3") bad else null }
            refresh()
            assertEquals(listOf(1L, 2L), app.onPhone())
        }
        app.handler = { null }
        app.server.close()
        refresh()
        assertEquals(listOf(1L, 2L), app.onPhone())
        assertEquals(2, app.item().getInt("done"))
    }

    @Test
    fun anEmptiedPlaylistIsEmptied() {
        app.playlist(5, song(1))
        app.signedIn()
        app.keep("playlist", 5)
        app.load()
        app.playlist(5)
        refresh()
        assertTrue(app.onPhone().isEmpty())
    }

    @Test
    fun likedSongsComeWithAllPages() {
        app.handler = {
            if (it.path != "/api/likes") {
                null
            } else if (it.url.queryParameter("cursor") == null) {
                answer(200, """{"items":[${song(1)}],"next":"two"}""")
            } else {
                answer(200, """{"items":[${song(2)}]}""")
            }
        }
        app.signedIn()
        app.keep("liked", 0)
        app.load()
        assertEquals(listOf(1L, 2L), app.onPhone())
    }

    private fun mix(id: Long, position: Int, vararg ids: Long) {
        app.answers["/api/mixes/$id"] = JSONObject().put("id", id).put("kind", "daily").put("position", position)
            .put("tracks", org.json.JSONArray(ids.map { JSONObject().put("track", song(it)) })).toString()
    }

    private fun mixRequests() = app.seen.map { it.path }.filter { it.startsWith("/api/mixes") }

    @Test
    fun theMixesAreRenewedBeforeTheyAreCompared() {
        app.answers["/api/mixes"] = """{"items":[]}"""
        mix(2, 1, 1)
        mix(4, 2, 2)
        app.signedIn()
        app.keep("mix", 2)
        // Also when a single one is added.
        assertEquals("/api/mixes", mixRequests().first())
        app.keep("mix", 4)
        app.load()
        // The number the web app shows.
        assertEquals("Daily mix 1", app.item("mix").getString("title"))
        app.seen.clear()
        refresh()
        assertEquals(listOf("/api/mixes", "/api/mixes/2", "/api/mixes/4"), mixRequests())
    }

    @Test
    fun withoutRenewedMixesNoneIsMarkedGone() {
        app.answers["/api/mixes"] = """{"items":[]}"""
        mix(2, 1, 1)
        app.signedIn()
        app.keep("mix", 2)
        app.load()
        app.answers.remove("/api/mixes/2")
        for (bad in listOf(answer(500), answer(404), answer(200, "<html/>"))) {
            app.handler = { if (it.path == "/api/mixes") bad else null }
            app.seen.clear()
            refresh()
            assertEquals(listOf("/api/mixes"), mixRequests())
            assertFalse(app.item("mix").getBoolean("gone"))
            assertEquals(listOf(1L), app.onPhone())
        }
        app.handler = { null }
        refresh()
        assertTrue(app.item("mix").getBoolean("gone"))
    }

    @Test
    fun othersOnlyLearnHowMuchSpaceIsTaken() {
        kept(1, 2)
        app.signedIn(userId = 2)
        assertTrue(app.onPhone().isEmpty())
        assertEquals(0, app.overview().getJSONArray("items").length())
        assertEquals(0, app.overview().getLong("bytes"))
        assertTrue(app.overview().getLong("others") > 0)
        app.say(JSONObject().put("type", "downloads").put("action", "clearOthers"))
        app.settle()
        assertEquals(0, app.overview().getLong("others"))
        app.signedIn(userId = 1)
        assertTrue(app.onPhone().isEmpty())
    }

    @Test
    fun signingOutKeepsTheDownloadsForTheSamePerson() {
        kept(1, 2)
        val status = File(app.context.filesDir, "offline/status.json")
        assertTrue(status.isFile)
        app.command("stop") { put("forget", true) }
        app.settle()
        assertFalse(status.exists())
        assertTrue(app.onPhone().isEmpty())
        app.signedIn()
        assertEquals(listOf(1L, 2L), app.onPhone())
    }

    @Test
    fun theDownloadsMoveFromTheAddressToTheServersId() {
        app.album(3, song(1))
        app.signedIn(serverId = "")
        app.keep("album", 3)
        app.load()
        app.signedIn(serverId = "new-id")
        assertEquals("new-id", app.prefs.serverKey)
        assertEquals(listOf(1L), app.onPhone())
        app.restart()
        assertEquals(listOf(1L), app.onPhone())
    }

    @Test
    fun thePlayingFileIsDeletedLater() {
        kept(1, 2)
        app.queue(listOf(1, 2))
        app.settle()
        val playing = app.controller.playingFile!!
        app.keep("album", 3, on = false)
        assertTrue(playing.isFile)
        assertEquals(listOf(playing.name), app.store.audioDir(app.store.owner).list()!!.toList())
        app.controller.skipTo(1)
        app.store.sweep(app.store.owner, app.controller.playingFile)
        assertFalse(playing.exists())
    }

    private fun progress() = messages("downloadProgress")

    private fun second() {
        shadowOf(android.os.Looper.getMainLooper()).idleFor(1, TimeUnit.SECONDS)
    }

    @Test
    fun theProgressIsToldWhileASongComesInAndSomebodyLooks() {
        app.album(3, song(1))
        app.signedIn()
        app.keep("album", 3)
        app.controller.setVisible(true)
        val audio = Harness.wav(seconds = 20)
        // Slow enough to look at it on the way.
        app.handler = {
            if (!it.path.endsWith("/stream")) {
                null
            } else {
                MockResponse.Builder().addHeader("Content-Type", "audio/wav").body(Buffer().write(audio))
                    .throttleBody(16 * 1024, 200, TimeUnit.MILLISECONDS).build()
            }
        }
        second()
        assertTrue(progress().isEmpty())
        val run = Thread { app.downloads.work({ false }) }.apply { start() }
        app.await("progress") {
            second()
            progress().any { it.getInt("active") == 1 && it.getLong("bytes") > 0 && it.getLong("speed") > 0 }
        }
        // One chain only, however often it is asked for.
        app.hello()
        app.downloads.shown()
        app.settle()
        var before = progress().size
        repeat(3) { second() }
        assertEquals(before + 3, progress().size)

        app.controller.setVisible(false)
        second()
        before = progress().size
        repeat(3) { second() }
        assertEquals(before, progress().size)
        app.controller.setVisible(true)
        app.downloads.shown()
        second()
        assertEquals(before + 1, progress().size)

        app.downloads.detach(app.page)
        before = progress().size
        repeat(3) { second() }
        assertEquals(before, progress().size)
        app.hello()
        second()
        assertEquals(before + 1, progress().size)

        app.await("the end") { !run.isAlive }
        app.settle()
        val last = progress().last()
        assertEquals(listOf(0L, 0L, 0L), listOf("active", "bytes", "speed").map(last::getLong))
        before = progress().size
        repeat(3) { second() }
        assertEquals(before, progress().size)
        assertEquals(listOf(1L), app.onPhone())
    }

    @Test
    fun theSettingsAreKeptAndToldBack() {
        app.signedIn()
        app.say(JSONObject().put("type", "downloadSettings").put("quality", "low").put("wifiOnly", false).put("offline", true))
        app.settle()
        val told = app.overview()
        assertEquals("low", told.getString("quality"))
        assertFalse(told.getBoolean("wifiOnly"))
        assertTrue(told.getBoolean("forced"))
        assertTrue(told.getBoolean("offline"))
    }
}
