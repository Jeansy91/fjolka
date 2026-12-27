package io.github.jeansy91.fjolka

import io.github.jeansy91.fjolka.offline.Reach
import io.github.jeansy91.fjolka.offline.WebShell
import mockwebserver3.MockResponse
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import java.io.File
import java.security.MessageDigest

/** Without the server: its answers, the copy of its web app and finding out. */
@RunWith(RobolectricTestRunner::class)
class OfflineTest {
    @get:Rule
    val app = Harness()

    private val server get() = Fjolka.offlineServer(app.context)
    private val web get() = Fjolka.offlineWeb(app.context)

    private fun sha(text: String) =
        MessageDigest.getInstance("SHA-256").digest(text.toByteArray()).joinToString("") { "%02x".format(it) }

    private fun entry(path: String, content: String) =
        JSONObject().put("path", path).put("size", content.length).put("sha256", sha(content))

    private fun webApp(version: String, files: Map<String, String>, manifest: List<JSONObject>? = null) {
        app.answers["/api/app/web"] = JSONObject().put("version", version)
            .put("files", JSONArray(manifest ?: files.map { entry(it.key, it.value) })).toString()
        app.handler = { request ->
            val name = request.path.removePrefix("/").ifEmpty { "index.html" }
            files[name]?.let { answer(200, it, "Content-Security-Policy" to "default-src 'self'") }
        }
    }

    private val files = mapOf("index.html" to "<p>app</p>", "assets/a.js" to "go()")

    private fun downloaded() {
        val one = song(1).put("title", "Jóga").put("discNo", 1).put("trackNo", 2)
        val two = song(2).put("trackNo", 1).put("discNo", 1)
        val elsewhere = song(4).put("album", JSONObject().put("id", 9).put("name", "Sampler"))
            .put("artist", JSONObject().put("id", 8).put("name", "Björk")).put("liked", true).put("lossless", true)
        app.album(3, one, two, song(3))
        app.playlist(5, elsewhere, one)
        app.playlist(6, song(3), own = false, name = "Theirs")
        app.answers["/api/mixes"] = """{"items":[{"id":2,"kind":"discovery","position":0}]}"""
        app.answers["/api/mixes/2"] = JSONObject().put("id", 2).put("kind", "discovery").put("position", 0)
            .put("artists", JSONArray()).put("albums", JSONArray()).put("trackCount", 9)
            .put("tracks", JSONArray(listOf(one, two).map { JSONObject().put("track", it).put("reason", JSONObject().put("code", "liked")) }))
            .toString()
        app.answers["/api/themes/4"] = JSONObject().put("id", 4).put("kind", "genre").put("name", "Jazz").put("icon", "piano")
            .put("tracks", JSONArray().put(JSONObject().put("track", two).put("reason", JSONObject().put("code", "genre"))))
            .toString()
        app.answers["/api/plays"] = """{"items":[
            {"track":${song(1)},"startedAt":"2026-12-20T10:00:00Z","skipped":false,"context":"album:3"},
            {"track":${song(77)},"startedAt":"2026-12-21T10:00:00Z","skipped":false,"context":""}]}"""
        webApp("v1", files)
        app.signedIn()
        app.keep("album", 3)
        app.keep("playlist", 5)
        app.keep("playlist", 6)
        app.keep("mix", 2)
        app.keep("theme", 4)
        app.load()
        app.say(JSONObject().put("type", "downloads").put("action", "refresh"))
        app.settle()
    }

    private fun get(path: String): JSONObject = server.get(path)!!
    private fun JSONObject.ids(key: String = "items", inner: String? = null): List<Long> = getJSONArray(key).let { a ->
        List(a.length()) { i -> a.getJSONObject(i).let { if (inner == null) it else it.getJSONObject(inner) }.getLong("id") }
    }

    @Test
    fun theAnswersLookLikeTheServers() {
        downloaded()
        assertEquals(listOf(3L, 9L), get("/api/albums").ids())
        val page = get("/api/albums?sort=title&limit=1")
        assertEquals(listOf(9L), get("/api/albums?limit=1&cursor=${page.getString("next")}").ids())
        val album = get("/api/albums/3")
        assertEquals("Artist", album.getJSONObject("artist").getString("name"))
        assertEquals(1999, album.getInt("year"))
        assertEquals(3, album.getInt("trackCount"))
        assertEquals(600_000, album.getLong("durationMs"))
        assertFalse(album.getBoolean("lossless"))
        assertTrue(get("/api/albums/9").getBoolean("lossless"))
        assertEquals(listOf(2L, 1L, 3L).toSet(), album.ids("tracks").toSet())
        assertTrue(album.ids("tracks").indexOf(2) < album.ids("tracks").indexOf(1))
        // An album of which only a playlist brought a song.
        assertEquals("Björk", get("/api/albums/9").getJSONObject("artist").getString("name"))

        assertEquals(listOf(7L, 8L), get("/api/artists").ids())
        val artist = get("/api/artists/7")
        assertEquals(listOf(3L), artist.ids("albums"))
        assertEquals(3, artist.getInt("trackCount"))
        assertTrue(artist.getJSONObject("bio").isNull("de"))
        assertEquals(3, get("/api/artists/7/tracks").getJSONArray("items").length())

        val own = get("/api/playlists").getJSONArray("items").getJSONObject(0)
        assertEquals("Road", own.getString("name"))
        assertEquals(2, own.getInt("songCount"))
        assertFalse(own.has("tracks"))
        assertFalse(own.getBoolean("blend"))
        assertEquals(listOf(6L), get("/api/playlists/shared").ids())
        assertEquals(listOf(4L, 1L), get("/api/playlists/5").ids("tracks"))
        assertEquals(listOf(4L), get("/api/likes").ids())

        assertEquals(2, get("/api/mixes").getJSONArray("items").getJSONObject(0).getInt("trackCount"))
        val mix = get("/api/mixes/2")
        assertEquals(listOf(1L, 2L), mix.ids("tracks", "track"))
        assertEquals("liked", mix.getJSONArray("tracks").getJSONObject(0).getJSONObject("reason").getString("code"))
        val themes = get("/api/themes?lang=de")
        assertEquals(listOf(4L), themes.ids("forYou"))
        assertEquals(0, themes.getJSONArray("mine").length())
        assertEquals("piano", themes.getJSONArray("forYou").getJSONObject(0).getString("icon"))
        assertEquals("Jazz", get("/api/themes/4?lang=en").getString("name"))

        val plays = get("/api/plays?limit=10").getJSONArray("items")
        assertEquals(1, plays.length())
        assertEquals("album:3", plays.getJSONObject(0).getString("context"))
        assertEquals(4, get("/api/stats").getInt("tracks"))

        // Neither case nor accents matter.
        assertEquals(listOf(1L), get("/api/search?q=JOGA").ids("tracks"))
        assertEquals(listOf(8L), get("/api/search?q=bjork").ids("artists"))
        assertEquals(listOf(4L), get("/api/search?q=bjork%20sampler").ids("tracks"))
        assertEquals(1, get("/api/search?q=albu&type=albums").getInt("total"))
        assertEquals(0, get("/api/search?q=").getJSONArray("tracks").length())

        val status = get("/api/auth/status")
        assertTrue(status.getBoolean("offline"))
        assertEquals("Ann", status.getJSONObject("user").getString("displayName"))
        assertEquals(1, get("/api/me").getLong("id"))
    }

    @Test
    fun everythingElseSaysOffline() {
        downloaded()
        for ((method, path) in listOf(
            "GET" to "/api/radio", "GET" to "/api/albums/random", "GET" to "/api/albums/999", "GET" to "/api/playlists/999",
            "GET" to "/api/tracks/1/stream", "POST" to "/api/plays", "PUT" to "/api/likes/1", "GET" to "/api/users",
        )) {
            val answer = server.handle(method, path, null)
            assertEquals(path, 503, answer.status)
            assertEquals("offline", JSONObject(answer.body.decodeToString()).getString("code"))
            assertEquals("default-src 'self'", answer.headers["Content-Security-Policy"])
        }
    }

    @Test
    fun thePageIsServedFromThePhoneOnlyOffline() {
        app.answers["/api/albums/3/cover"] = "picture"
        downloaded()
        assertNull(web.intercept("GET", "${app.origin}/api/me"))
        app.say(JSONObject().put("type", "downloadSettings").put("offline", true))
        app.settle()
        assertTrue(web.ready())
        assertEquals("go()", web.intercept("GET", "${app.origin}/assets/a.js")!!.body.decodeToString())
        for (path in listOf("/", "/library/albums", "/index.html", "/..%2F..%2Fdownloads%2Fdownloads.db")) {
            val page = web.intercept("GET", app.origin + path)!!
            assertEquals(path, "<p>app</p>", page.body.decodeToString())
            assertEquals("text/html; charset=utf-8", page.type)
            assertEquals("default-src 'self'", page.headers["Content-Security-Policy"])
        }
        assertEquals("picture", web.intercept("GET", "${app.origin}/api/albums/3/cover?size=256&v=2")!!.body.decodeToString())
        assertNull(web.intercept("GET", "https://elsewhere.example/api/me"))
        // Signed out: nothing is shown any more.
        app.command("stop") { put("forget", true) }
        app.settle()
        app.say(JSONObject().put("type", "downloadSettings").put("offline", true))
        app.settle()
        assertFalse(web.ready())
        assertNull(web.intercept("GET", "${app.origin}/"))
    }

    private fun shellFiles() = File(app.context.filesDir, "offline/web").walk().filter { it.isFile }.map { it.name }.toSet()

    @Test
    fun aNewWebAppIsTakenOnlyWhenComplete() {
        webApp("v1", files)
        app.signedIn()
        app.say(JSONObject().put("type", "downloadSettings").put("offline", true))
        app.settle()
        fun script() = web.intercept("GET", "${app.origin}/assets/a.js")!!.body.decodeToString()
        assertEquals("go()", script())
        val shell = WebShell(File(app.context.filesDir, "offline/web"), Fjolka.api(app.context), Fjolka.http(app.context), app.prefs)
        // One file isn't what the list says.
        webApp("v2", mapOf("index.html" to "<p>new</p>", "assets/a.js" to "bad"), listOf(entry("index.html", "<p>new</p>"), entry("assets/a.js", "good")))
        shell.update()
        assertEquals("go()", shell.file("assets/a.js")!!.readText())
        webApp("v3", mapOf("index.html" to "<p>new</p>", "assets/a.js" to "new()"))
        shell.update()
        assertEquals("new()", shell.file("assets/a.js")!!.readText())
    }

    @Test
    fun noPathLeavesTheFolder() {
        for (path in listOf("../x", "a/../../x", "/etc/passwd", "a//b", "./a", "a\\..\\x", "", "a/.", "a\u0000b")) {
            assertFalse(path, WebShell.safe(path))
        }
        assertTrue(WebShell.safe("assets/index-1a.js"))
        webApp("v1", files, files.map { entry(it.key, it.value) } + entry("../../evil", "x"))
        app.signedIn()
        assertTrue(shellFiles().isEmpty())
        assertFalse(File(app.context.filesDir, "evil").exists())
        assertFalse(web.ready())
    }

    @Test
    fun reachFollowsNetworkHealthAndTheSwitch() {
        var network = true
        var healthy = true
        var forced = false
        var probes = 0
        val told = mutableListOf<Boolean>()
        val reach = Reach(
            { network }, { probes++; healthy }, { forced }, { it.run() },
            android.os.Handler(android.os.Looper.getMainLooper()),
        )
        reach.listen { told.add(it) }
        fun check(): Boolean {
            reach.check()
            app.idle()
            return reach.offline
        }
        assertFalse(check())
        healthy = false
        assertTrue(check())
        healthy = true
        assertFalse(check())
        network = false
        val before = probes
        assertTrue(check())
        assertEquals(before, probes)
        // The network is back, the server isn't: no moment of "online" in between.
        network = true
        healthy = false
        assertTrue(check())
        healthy = true
        assertFalse(check())
        forced = true
        assertTrue(check())
        forced = false
        assertFalse(check())
        assertEquals(listOf(true, false, true, false, true, false), told)
        reach.lost()
        assertTrue(reach.offline)
        reach.failed()
        app.idle()
        assertFalse(reach.unreachable)
    }

    @Test
    fun aRequestWithoutAnswerAsksTheHealthCheck() {
        app.handler = { if (it.path == "/api/health") MockResponse.Builder().code(502).build() else null }
        val reach = Fjolka.reach(app.context)
        reach.failed()
        app.await("offline") { reach.offline }
    }
}
