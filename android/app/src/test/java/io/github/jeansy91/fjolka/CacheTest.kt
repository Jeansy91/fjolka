@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka

import android.net.Uri
import android.os.Looper
import androidx.media3.common.Player
import androidx.media3.datasource.DataSpec
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.test.utils.FakeClock
import androidx.media3.test.utils.TestExoPlayerBuilder
import io.github.jeansy91.fjolka.bridge.PageMessage
import io.github.jeansy91.fjolka.cache.CachingDataSource
import io.github.jeansy91.fjolka.cache.SongCache
import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.downloads.AudioCheck
import io.github.jeansy91.fjolka.downloads.Downloader
import io.github.jeansy91.fjolka.player.OriginDataSource
import io.github.jeansy91.fjolka.player.PlayerFactory
import mockwebserver3.MockResponse
import mockwebserver3.SocketEffect
import okio.Buffer
import org.json.JSONObject
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import java.io.File
import java.io.IOException
import java.util.concurrent.TimeUnit

/** The song cache: what it keeps, what fills it and what plays from it. */
@RunWith(RobolectricTestRunner::class)
class CacheTest {
    @get:Rule
    val app = Harness()

    private val audio = Harness.wav(seconds = 2)
    private var duration: Long? = 200_000
    private var space = 10L shl 30
    private var metered = false

    private val controller get() = app.controller
    private val cache get() = Fjolka.songCache(app.context)

    @Before
    fun prepare() {
        Fjolka.audioCheck = AudioCheck { duration }
        Fjolka.freeSpace = { space }
        Fjolka.metered = { metered }
    }

    private fun track(id: Long) = Track.from(Harness.track(id))!!
    private fun url(id: Long) = "${app.origin}/api/tracks/$id/stream"
    private fun key(id: Long, url: String = url(id)) = SongCache.key(app.prefs.serverKey!!, track(id), url)

    private fun put(key: String, size: Int = 100, cache: SongCache = this.cache): Boolean {
        val writer = cache.begin(key) ?: return false
        writer.part.writeBytes(ByteArray(size))
        return cache.commit(writer)
    }

    // A cache of its own, with a clock that counts.
    private var tick = 0L
    private fun small(limit: Long): SongCache {
        app.prefs.cacheLimit = limit
        return SongCache(File(app.context.filesDir, "small"), app.prefs, { space }, { duration }) { ++tick * 1000 }
    }

    private fun read(id: Long, position: Long = 0, stopAfter: Int = Int.MAX_VALUE, path: String = url(id)): ByteArray {
        val source = CachingDataSource.Factory(OriginDataSource.Factory(Fjolka.http(app.context)), cache).createDataSource()
        val out = java.io.ByteArrayOutputStream()
        try {
            source.open(DataSpec.Builder().setUri(Uri.parse(path)).setPosition(position).setKey(key(id, path)).build())
            val buffer = ByteArray(1000)
            while (out.size() < stopAfter) {
                val n = source.read(buffer, 0, buffer.size)
                if (n < 0) break
                out.write(buffer, 0, n)
            }
        } finally {
            source.close()
            cache.drain()
        }
        return out.toByteArray()
    }

    @Test
    fun aReadStreamIsServedFromTheCacheAfterwards() {
        app.hello()
        assertArrayEquals(audio, read(1))
        assertEquals(1, app.streams().size)
        assertArrayEquals(audio, read(1))
        assertArrayEquals(audio.copyOfRange(5000, audio.size), read(1, position = 5000))
        assertEquals(1, app.streams().size)
    }

    @Test
    fun onlyACompleteSongIsKept() {
        app.hello()
        read(1, stopAfter = 1000)
        read(1, position = 1000)
        assertFalse(cache.has(key(1)))
        app.handler = {
            MockResponse.Builder().addHeader("Content-Type", "audio/wav").body(Buffer().write(audio))
                .setHeader("Content-Length", audio.size + 100)
                .onResponseEnd(SocketEffect.ShutdownConnection).build()
        }
        try {
            read(1)
        } catch (_: IOException) {
        }
        assertFalse(cache.has(key(1)))
        app.handler = { answer(200, "<html/>", "Content-Type" to "text/html") }
        read(1)
        assertFalse(cache.has(key(1)))
        app.handler = {
            MockResponse.Builder().addHeader("Content-Type", "audio/ogg").chunkedBody(Buffer().write(audio), 4096).build()
        }
        duration = 100_000
        read(1)
        assertFalse(cache.has(key(1)))
        duration = 190_000
        read(1)
        assertTrue(cache.has(key(1)))
        assertEquals(1, File(app.context.filesDir, "songcache").list()!!.count { it != "wanted" })
    }

    @Test
    fun onlyOneReaderWrites() {
        app.hello()
        val first = cache.begin(key(1))!!
        assertNull(cache.begin(key(1)))
        assertArrayEquals(audio, read(1))
        assertFalse(cache.has(key(1)))
        cache.abort(first)
    }

    @Test
    fun anotherFileOrQualityIsAnotherKey() {
        app.hello()
        val replaced = Track.from(Harness.track(1, format = "flac"))!!
        assertNotEquals(key(1), SongCache.key(app.prefs.serverKey!!, replaced, url(1)))
        assertNotEquals(key(1), key(1, url(1) + "?format=opus&bitrate=320"))
        assertNotEquals(key(1), SongCache.key("other", track(1), url(1)))
    }

    @Test
    fun theLongestUnusedGoesFirst() {
        val c = small(300)
        for (name in listOf("a-1", "b-1", "c-1")) assertTrue(put(name, cache = c))
        c.open("a-1")
        c.release("a-1")
        assertTrue(put("d-1", cache = c))
        assertEquals(listOf(true, false, true, true), listOf("a-1", "b-1", "c-1", "d-1").map(c::has))
        assertEquals(300, c.bytes)
        assertFalse(put("e-1", size = 400, cache = c))
        assertEquals(3, c.count)
    }

    @Test
    fun wantedSongsStayAndNothingGoesInCircles() {
        val c = small(300)
        for (name in listOf("a-1", "b-1", "c-1")) put(name, cache = c)
        c.want(queue = listOf("a-1", "d-1"), lists = listOf("b-1", "e-1"))
        // The unwanted one goes first, then the lowest priority.
        assertTrue(put("d-1", cache = c))
        assertFalse(c.has("c-1"))
        // Lower than what is there: it doesn't push anything out.
        assertFalse(put("e-1", cache = c))
        assertEquals(listOf(true, true, true), listOf("a-1", "b-1", "d-1").map(c::has))
        c.want(queue = listOf("e-1"), lists = emptyList())
        assertTrue(put("e-1", cache = c))
    }

    @Test
    fun aRestartKnowsWhatIsWanted() {
        val c = small(200)
        put("a-1", cache = c)
        put("b-1", cache = c)
        c.want(queue = listOf("a-1"))
        val again = small(100)
        assertTrue(again.has("a-1"))
        assertFalse(again.has("b-1"))
    }

    @Test
    fun aSmallerLimitShrinksAndNoneEmpties() {
        val c = small(300)
        for (name in listOf("a-1", "b-1", "c-1")) put(name, cache = c)
        c.open("a-1")
        c.setLimit(100)
        // What is being played stays.
        assertTrue(c.has("a-1"))
        assertEquals(100, c.bytes)
        c.release("a-1")
        c.setLimit(0)
        assertEquals(0, c.count)
        assertNull(c.begin("a-1"))
    }

    @Test
    fun thereIsAlwaysSpaceLeftAndAVanishedFileIsNoticed() {
        val c = small(1000)
        put("a-1", cache = c)
        space = 0
        assertFalse(put("b-1", cache = c))
        space = 10L shl 30
        File(app.context.filesDir, "small/a-1").delete()
        assertFalse(c.has("a-1"))
        assertEquals(0, c.bytes)
    }

    private fun errors() = app.messages.filter { it.getString("type") == "error" }
    private fun offline() {
        app.say(JSONObject().put("type", "downloadSettings").put("offline", true))
        app.settle()
    }

    @Test
    fun offlineTheCachedSongsPlay() {
        app.hello()
        read(1)
        read(3)
        offline()
        val before = app.streams().size
        app.queue(listOf(1, 2, 3), play = true)
        app.await("the last song") { controller.currentIndex == 2 }
        app.await("the end") { !controller.player.playWhenReady }
        // The player may look ahead at the song that isn't here; the cached ones ask nothing.
        assertEquals(listOf(2L), songs().drop(before).distinct().ifEmpty { listOf(2L) })
        assertTrue(errors().isEmpty())
    }

    @Test
    fun aBrokenCachedFileIsStreamed() {
        app.hello()
        put(key(1))
        app.queue(listOf(1))
        app.command("play")
        app.await("the stream") { app.streams().isNotEmpty() && controller.player.playbackState != Player.STATE_IDLE }
        app.await("the new copy") { cache.has(key(1)) && cache.size(key(1)) == audio.size.toLong() }
        assertTrue(errors().isEmpty())
    }

    @Test
    fun offlineACachedTranscodeCanBeSought() {
        app.hello(quality = "high", transcode = true)
        val writer = cache.begin(key(1, url(1) + "?format=opus&bitrate=192"))!!
        writer.part.writeBytes(Harness.wav(seconds = 200))
        assertTrue(cache.commit(writer))
        offline()
        app.queue(listOf(1), play = false)
        app.command("play")
        app.command("seek") { put("position", 100) }
        app.await("there") { controller.player.playbackState == Player.STATE_READY }
        // It plays on from there.
        assertTrue(controller.positionMs in 100_000L..101_000L)
        assertTrue(app.streams().isEmpty())
    }

    // A player that doesn't go on by itself: what else is loaded is the prefetcher's.
    private fun still() {
        Fjolka.playerFactory = { c, http ->
            TestExoPlayerBuilder(c).setClock(FakeClock(false))
                .setMediaSourceFactory(PlayerFactory.mediaSources(http, Fjolka.songCache(c)))
                .setLoadControl(DefaultLoadControl.Builder().setBufferDurationsMs(500, 500, 100, 100).build()).build()
        }
    }

    private fun songs() = app.streams().map { it.substringAfter("/api/tracks/").substringBefore('/').toLong() }

    private fun prefetched() {
        Fjolka.prefetcher(app.context).drain()
        app.idle()
    }

    @Test
    fun theNextSongsOfTheQueueAreLoaded() {
        still()
        app.playlist(5, song(3))
        app.signedIn()
        app.keep("playlist", 5)
        app.load()
        put(key(4))
        app.seen.clear()
        app.queue((1L..13L).toList(), play = true)
        app.await("the queue") { cache.has(key(11)) }
        prefetched()
        // Ten ahead; 3 is downloaded, 4 cached already. The player may ask for the next one too.
        assertEquals(listOf(2L, 5L, 6L, 7L, 8L, 9L, 10L, 11L), songs().filter { it != 1L }.distinct())
        assertFalse(cache.has(key(12)))
    }

    @Test
    fun onAMeteredNetworkOnlyIfWanted() {
        still()
        metered = true
        // So long that the player stops in it: once a song is loaded whole, it goes on to the next one itself.
        app.handler = { request ->
            if (request.url.encodedPath != "/api/tracks/1/stream") null
            else MockResponse.Builder().addHeader("Content-Type", "audio/wav").body(Buffer().write(Harness.wav(seconds = 200))).build()
        }
        app.hello()
        app.queue(listOf(1, 2, 3, 4), play = true)
        repeat(20) { app.idle(); Thread.sleep(10) }
        assertEquals(listOf(1L), songs().distinct())
        app.say(JSONObject().put("type", "cache").put("mobile", true))
        app.await("the queue") { cache.has(key(4)) }
    }

    @Test
    fun theListsLatelyHeardFillHalfTheCache() {
        app.album(3, song(1), song(2))
        app.playlist(5, song(2), song(3), song(4))
        app.answers["/api/plays"] = """{"items":[{"context":"playlist:5"},{"context":"radio:x"},{"context":"album:3"},
            {"context":"playlist:5"},{"context":""}]}"""
        app.signedIn()
        app.prefs.cacheLimit = audio.size * 6L + 100
        assertFalse(Fjolka.prefetcher(app.context).lists { false })
        // Half is three songs, in the order of the lists; the fourth is only asked for its size.
        assertEquals(listOf(2L, 3L, 4L, 1L), songs())
        assertEquals(3, cache.count)
        // Nothing new the next day.
        assertFalse(Fjolka.prefetcher(app.context).lists { false })
        assertEquals(3, cache.count)
        assertEquals(listOf(2L, 3L, 4L, 1L, 1L), songs())
        metered = true
        cache.clear()
        assertFalse(Fjolka.prefetcher(app.context).lists { false })
        assertEquals(0, cache.count)
    }

    private fun report() = app.messages.last { it.getString("type") == "cache" }

    @Test
    fun thePageSetsAndSeesTheCache() {
        app.hello()
        assertEquals(2_000_000_000L, report().getLong("limit"))
        assertFalse(report().getBoolean("mobile"))
        assertTrue(report().getBoolean("playlists"))
        assertEquals(listOf("plan"), app.jobs.lists.toList())
        put(key(1))
        app.say(JSONObject().put("type", "cache").put("mobile", true).put("playlists", false))
        shadowOf(Looper.getMainLooper()).idleFor(1, TimeUnit.SECONDS)
        assertTrue(report().getBoolean("mobile"))
        assertEquals(1, report().getInt("songs"))
        assertEquals(100, report().getLong("bytes"))
        assertEquals("cancel", app.jobs.lists.last())
        app.say(JSONObject().put("type", "cache").put("action", "clear"))
        assertEquals(0, cache.count)
        app.say(JSONObject().put("type", "cache").put("limit", -5))
        assertEquals(0L, app.prefs.cacheLimit)
        app.say(JSONObject().put("type", "cache").put("limit", 1e20))
        assertEquals(1_000_000_000_000L, app.prefs.cacheLimit)
        assertEquals(PageMessage.Cache(null, null, null, false), PageMessage.parse("""{"type":"cache","limit":"9"}"""))
    }

    // Free space that the cache's files take away from.
    private fun phone(total: Long) {
        val dir = File(app.context.filesDir, "songcache")
        Fjolka.freeSpace = { total - dir.walk().filter { it.isFile && it.name != "wanted" }.sumOf { it.length() } }
    }

    @Test
    fun aDownloadGoesBeforeTheCache() {
        app.album(3, song(1))
        app.signedIn()
        for (id in 2L..4L) put(key(id), size = 100_000)
        cache.open(key(2))
        // 50 kB short of what downloads need.
        phone(Downloader.MIN_FREE + 250_000)
        app.keep("album", 3)
        app.load()
        assertEquals(listOf(1L), app.onPhone())
        // What plays stays; only as much went as was needed.
        assertTrue(cache.has(key(2)))
        assertEquals(2, cache.count)
        // And the cache doesn't take the space back.
        assertFalse(put(key(5), size = 10))
        assertEquals(2, cache.count)
    }

    @Test
    fun withoutAnythingToGiveUpTheDownloadWaits() {
        app.album(3, song(1))
        app.signedIn()
        put(key(2))
        phone(Downloader.MIN_FREE - 1)
        app.keep("album", 3)
        app.load()
        assertTrue(app.onPhone().isEmpty())
        assertEquals(0, cache.count)
        assertEquals("space", app.overview().getString("reason"))
    }

    @Test
    fun clearingAndSigningOutLeaveTheDownloads() {
        app.album(3, song(1))
        app.signedIn()
        app.keep("album", 3)
        app.load()
        val bytes = app.overview().getLong("bytes")
        put(key(2))
        assertEquals(bytes, app.overview().getLong("bytes"))
        assertEquals(0, app.overview().getLong("others"))
        app.say(JSONObject().put("type", "cache").put("action", "clear"))
        assertEquals(listOf(1L), app.onPhone())
        put(key(2))
        app.command("stop") { put("forget", true) }
        assertEquals(0, cache.count)
        put(key(2))
        controller.reset()
        assertEquals(0, cache.count)
    }
}
