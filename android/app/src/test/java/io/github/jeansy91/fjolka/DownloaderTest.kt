package io.github.jeansy91.fjolka

import io.github.jeansy91.fjolka.downloads.AudioCheck
import io.github.jeansy91.fjolka.downloads.Downloader
import io.github.jeansy91.fjolka.downloads.SongRow
import mockwebserver3.MockResponse
import okio.Buffer
import org.json.JSONObject
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import java.io.File
import java.util.concurrent.ConcurrentLinkedQueue
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

/** Loading the files: whole or not at all. */
@RunWith(RobolectricTestRunner::class)
class DownloaderTest {
    @get:Rule
    val app = Harness()

    private val audio = Harness.wav(seconds = 2)
    private var duration: Long? = 200_000
    private var space = 10L shl 30

    @Before
    fun prepare() {
        Fjolka.audioCheck = AudioCheck { duration }
        Fjolka.freeSpace = { space }
        app.album(3, song(1))
    }

    private fun want(transcode: Boolean = false) {
        app.signedIn()
        if (transcode) {
            app.hello(transcode = true)
            app.settle()
        }
        app.keep("album", 3)
    }

    private fun row(): SongRow = app.store.song(app.store.owner, 1)!!
    private fun part() = File(app.store.audioDir(app.store.owner), "1.part")

    private fun leavePart(bytes: Int, url: String = "${app.origin}/api/tracks/1/stream") {
        part().writeBytes(audio.copyOf(bytes))
        File(part().parentFile, "1.note").writeText(
            JSONObject().put("url", url).put("signature", row().signature).put("validator", "\"v1\"").toString(),
        )
    }

    @Test
    fun anInterruptedOriginalGoesOnWhereItStopped() {
        want()
        leavePart(1000)
        var range: String? = null
        var ifRange: String? = null
        app.handler = {
            if (!it.path.endsWith("/stream")) {
                null
            } else {
                range = it.headers["Range"]
                ifRange = it.headers["If-Range"]
                MockResponse.Builder().code(206)
                    .addHeader("Content-Type", "audio/wav")
                    .addHeader("Content-Range", "bytes 1000-${audio.size - 1}/${audio.size}")
                    .body(Buffer().write(audio, 1000, audio.size - 1000)).build()
            }
        }
        app.load()
        assertEquals("bytes=1000-", range)
        assertEquals("\"v1\"", ifRange)
        assertArrayEquals(audio, app.store.file(1)!!.readBytes())
    }

    @Test
    fun aChangedFileStartsOver() {
        want()
        part().writeBytes(ByteArray(1000) { 9 })
        File(part().parentFile, "1.note").writeText(
            JSONObject().put("url", "${app.origin}/api/tracks/1/stream").put("signature", row().signature)
                .put("validator", "\"old\"").toString(),
        )
        // The server sends everything when If-Range doesn't fit.
        app.load()
        assertArrayEquals(audio, app.store.file(1)!!.readBytes())
    }

    private fun live() = MockResponse.Builder().addHeader("Content-Type", "audio/ogg")
        .chunkedBody(Buffer().write(audio), 4096).build()

    @Test
    fun aShortTranscodeDoesNotCount() {
        duration = 100_000
        app.handler = { if (it.path.endsWith("/stream")) live() else null }
        want(transcode = true)
        app.load()
        assertEquals(3, app.streams().size)
        assertTrue(app.streams().first().contains("format=opus&bitrate=320"))
        assertEquals(1, app.item().getInt("failed"))
        assertTrue(app.onPhone().isEmpty())
        assertEquals(0, app.store.audioDir(app.store.owner).list()!!.size)
        // Asked to try again, and this time it is all there.
        duration = 199_000
        app.say(JSONObject().put("type", "downloads").put("action", "retry"))
        app.settle()
        app.load()
        assertEquals(listOf(1L), app.onPhone())
    }

    @Test
    fun aBrokenOffTransferDoesNotCount() {
        app.handler = {
            if (!it.path.endsWith("/stream")) {
                null
            } else {
                MockResponse.Builder().addHeader("Content-Type", "audio/wav").body(Buffer().write(audio))
                    .setHeader("Content-Length", audio.size + 100)
                    .onResponseEnd(mockwebserver3.SocketEffect.ShutdownConnection).build()
            }
        }
        want()
        app.load()
        assertTrue(app.onPhone().isEmpty())
        assertEquals(1, app.item().getInt("failed"))
    }

    @Test
    fun aLoginPageIsNotASong() {
        app.handler = { if (it.path.endsWith("/stream")) answer(200, "<html/>", "Content-Type" to "text/html") else null }
        want()
        app.load()
        assertTrue(app.onPhone().isEmpty())
    }

    @Test
    fun aRefusedSongFailsAfterThreeTries() {
        app.streamStatus = { 422 }
        want()
        app.load()
        assertEquals(3, app.streams().size)
        assertEquals(SongRow.FAILED, row().state)
    }

    @Test
    fun a503WithoutRetryAfterCounts() {
        app.streamStatus = { 503 }
        want()
        app.load()
        assertEquals(3, app.streams().size)
        assertEquals(SongRow.FAILED, row().state)
    }

    @Test
    fun aBusyServerIsAskedAgainAndNothingCounts() {
        // More refusals than a song has tries.
        val after = ConcurrentLinkedQueue(listOf("7", "0", "120", "soon"))
        val pauses = CopyOnWriteArrayList<Long>()
        Fjolka.retryPause = { pauses.add(it) }
        app.handler = { request ->
            if (!request.path.endsWith("/stream")) null else after.poll()?.let { answer(503, "", "Retry-After" to it) }
        }
        want()
        app.load()
        assertEquals(listOf(7000L, 1000L, 30_000L, 2000L), pauses)
        assertEquals(5, app.streams().size)
        assertTrue(app.seen.none { it.path == "/api/health" })
        assertEquals(listOf(1L), app.onPhone())
    }

    @Test
    fun downloadsSayTheyCanWait() {
        val priorities = CopyOnWriteArrayList<String?>()
        app.handler = {
            if (it.path.endsWith("/stream")) priorities.add(it.headers["X-Fjolka-Priority"])
            null
        }
        want()
        app.load()
        assertEquals(listOf("background"), priorities)
    }

    @Test
    fun sixSongsLoadAtTheSameTime() {
        app.album(3, *(1L..6L).map(::song).toTypedArray())
        // No stream is answered before all six were asked for.
        val arrived = CountDownLatch(6)
        val alone = AtomicBoolean()
        app.handler = {
            if (it.path.endsWith("/stream")) {
                arrived.countDown()
                if (!arrived.await(5, TimeUnit.SECONDS)) alone.set(true)
            }
            null
        }
        want()
        app.load()
        assertFalse(alone.get())
        assertEquals((1L..6L).toList(), app.onPhone())
    }

    @Test
    fun aLostSignInStops() {
        app.streamStatus = { 401 }
        want()
        app.load()
        assertEquals("unauthorized", app.overview().getString("reason"))
        assertEquals(SongRow.WANTED, row().state)
    }

    @Test
    fun withoutTheServerNothingCountsAgainstTheSong() {
        want()
        app.server.close()
        assertTrue(app.load())
        assertEquals(0, row().fails)
    }

    @Test
    fun downloadsPauseWhenSpaceRunsOut() {
        space = Downloader.MIN_FREE - 1
        want()
        app.load()
        assertTrue(app.streams().isEmpty())
        assertEquals("space", app.overview().getString("reason"))
        assertEquals("waiting", app.overview().getString("status"))
    }

    @Test
    fun aStoppedJobIsPlannedAgain() {
        want()
        assertTrue(app.downloads.work({ true }))
        assertEquals(SongRow.WANTED, row().state)
    }
}
