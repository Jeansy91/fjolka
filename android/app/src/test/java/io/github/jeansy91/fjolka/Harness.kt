@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka

import android.content.Context
import android.os.Looper
import androidx.media3.test.utils.FakeClock
import androidx.media3.test.utils.TestExoPlayerBuilder
import androidx.test.core.app.ApplicationProvider
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.downloads.Jobs
import io.github.jeansy91.fjolka.net.CookieSource
import io.github.jeansy91.fjolka.player.PageSink
import io.github.jeansy91.fjolka.player.PlayerController
import io.github.jeansy91.fjolka.player.PlayerFactory
import mockwebserver3.Dispatcher
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import mockwebserver3.RecordedRequest
import okio.Buffer
import org.json.JSONArray
import org.json.JSONObject
import org.junit.rules.ExternalResource
import org.robolectric.Shadows.shadowOf
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.concurrent.CopyOnWriteArrayList

class FakeJobs : Jobs {
    val planned = CopyOnWriteArrayList<String>()
    override fun download(tapped: Boolean) {
        planned.add(if (tapped) "tapped" else "download")
    }
    override fun daily() = Unit
    override fun cancel() {
        planned.add("cancel")
    }
    val lists = CopyOnWriteArrayList<String>()
    override fun lists() {
        lists.add("plan")
    }
    override fun cancelLists() {
        lists.add("cancel")
    }
}

/** A request the fake server got. */
data class Seen(val method: String, val path: String, val body: String, val cookie: String?)

/** A tiny Fjolka server, a signed-in app talking to it and a page. */
class Harness : ExternalResource() {
    val context: Context = ApplicationProvider.getApplicationContext()
    val server = MockWebServer()
    val seen = CopyOnWriteArrayList<Seen>()

    /** Path (without query) to JSON answer; a test adds what it needs. */
    val answers = mutableMapOf<String, String>()
    var status = 200
    /** Answers that need more than a body; null: go on as usual. */
    var handler: (RecordedRequest) -> MockResponse? = { null }
    /** What the app asked JobScheduler for. */
    val jobs = FakeJobs()
    /** The status a stream request gets, by its path and query. */
    var streamStatus: (String) -> Int = { 200 }
    /** What a transcode sends, without a length. */
    var transcode = wav(seconds = 2)
    val messages = mutableListOf<JSONObject>()
    val page = PageSink { messages.add(JSONObject(it)) }
    var time = 1000L
    lateinit var origin: String
    private var seq = 0

    val controller: PlayerController get() = Fjolka.controller(context)
    val prefs get() = Prefs(context)

    override fun before() {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.url.encodedPath
                val query = request.url.encodedQuery
                seen.add(
                    Seen(
                        request.method, path + (query?.let { "?$it" } ?: ""),
                        request.body?.utf8().orEmpty(), request.headers["Cookie"],
                    ),
                )
                if (status != 200) return MockResponse.Builder().code(status).build()
                handler(request)?.let { return it }
                if (path.endsWith("/stream")) {
                    val code = streamStatus(path + "?" + query.orEmpty())
                    if (code != 200) return MockResponse.Builder().code(code).build()
                    val live = query?.contains("format=") == true
                    val audio = Buffer().write(if (live) transcode else wav(seconds = 2))
                    // A live transcode has no length.
                    return MockResponse.Builder().addHeader("Content-Type", "audio/wav").let {
                        if (live) it.chunkedBody(audio, 4096) else it.body(audio)
                    }.build()
                }
                if (path == "/api/plays" && request.method == "POST" || (path.startsWith("/api/likes/") || path.startsWith("/api/dislikes/")) && request.method != "GET") return MockResponse.Builder().code(204).build()
                val answer = answers[path] ?: return MockResponse.Builder().code(404).build()
                return MockResponse.Builder().body(answer).build()
            }
        }
        server.start()
        origin = server.url("/").toString().trimEnd('/')
        prefs.origin = origin
        Fjolka.clock = { time }
        Fjolka.jobs = { jobs }
        Fjolka.retryPause = {}
        answers["/api/health"] = """{"status":"ok"}"""
        Fjolka.http(context).cookies = CookieSource { "fjolka_session=secret" }
        Fjolka.playerFactory = { c, http ->
            TestExoPlayerBuilder(c).setClock(FakeClock(true)).setMediaSourceFactory(PlayerFactory.mediaSources(http, Fjolka.songCache(c))).setLoadControl(PlayerFactory.farAhead(c)).build()
        }
    }

    override fun after() {
        Fjolka.reset(context)
        server.close()
    }

    /** A new process with the same files and settings. */
    fun restart() {
        controller.save()
        idle()
        controller.awaitSaved()
        val cookies = Fjolka.http(context).cookies
        val factory = Fjolka.playerFactory
        Fjolka.reset(context)
        Fjolka.clock = { time }
        Fjolka.playerFactory = factory
        Fjolka.jobs = { jobs }
        Fjolka.retryPause = {}
        Fjolka.http(context).cookies = cookies
    }

    fun idle() = shadowOf(Looper.getMainLooper()).idle()

    fun await(what: String = "condition", condition: () -> Boolean) {
        val end = System.currentTimeMillis() + 10_000
        while (true) {
            idle()
            if (condition()) return
            check(System.currentTimeMillis() < end) { "timed out waiting for $what" }
            Thread.sleep(10)
        }
    }

    // What the page does.

    fun say(message: JSONObject) {
        controller.onPageMessage(message.toString(), page)
        idle()
    }

    fun command(type: String, fill: JSONObject.() -> Unit = {}) =
        say(JSONObject().put("type", type).put("seq", ++seq).apply(fill))

    fun hello(userId: Long = 1, quality: String = "original", transcode: Boolean = false) = say(
        JSONObject().put("type", "hello").put("v", 1).put("userId", userId)
            .put("quality", quality).put("transcode", transcode).put("range", 1),
    )

    fun queue(
        ids: List<Long>,
        keys: List<Long> = ids,
        index: Int = 0,
        listenedMs: Long? = 0,
        position: Double = 0.0,
        play: Boolean = false,
        context: String = "album:1",
        radio: JSONObject? = null,
    ) = command("queue") {
        put("tracks", JSONArray(ids.map { track(it) }))
        put("keys", JSONArray(keys))
        put("index", index)
        put("context", context)
        put("radio", radio ?: JSONObject.NULL)
        if (listenedMs != null) {
            put("position", position)
            put("play", play)
            put("startedAt", "2026-12-24T10:00:00.000Z")
            put("listenedMs", listenedMs)
        }
    }

    fun states() = messages.filter { it.getString("type") == "state" }

    fun state(): JSONObject {
        idle()
        return states().last()
    }

    /** The play reports the server has received, after what is queued was sent. */
    fun reports(): List<JSONObject> {
        idle()
        controller.outbox.drain()
        return seen.filter { it.path == "/api/plays" }.map { JSONObject(it.body) }
    }

    companion object {
        fun track(id: Long, format: String = "wav", durationMs: Long = 200_000): JSONObject = JSONObject()
            .put("id", id).put("title", "Song $id")
            .put("artist", JSONObject().put("id", 7).put("name", "Artist"))
            .put("album", JSONObject().put("id", 3).put("name", "Album"))
            .put("durationMs", durationMs).put("format", format)
            .put("hasCover", true).put("coverRev", 2).put("liked", false).put("disliked", false)

        fun tracks(vararg ids: Long) = JSONArray(ids.map { track(it) })

        /** MP3 frames without a header that tells the length, like a live transcode. */
        fun mp3(frames: Int = 100): ByteArray {
            val frame = ByteArray(417)
            byteArrayOf(0xFF.toByte(), 0xFB.toByte(), 0x90.toByte(), 0xC4.toByte()).copyInto(frame)
            return ByteArray(frames * frame.size) { frame[it % frame.size] }
        }

        /** Silence: mono 16 bit at 8 kHz. */
        fun wav(seconds: Int): ByteArray {
            val data = seconds * 16_000
            return ByteBuffer.allocate(44 + data).order(ByteOrder.LITTLE_ENDIAN).apply {
                put("RIFF".toByteArray()).putInt(36 + data).put("WAVEfmt ".toByteArray())
                putInt(16).putShort(1).putShort(1).putInt(8000).putInt(16_000).putShort(2).putShort(16)
                put("data".toByteArray()).putInt(data)
            }.array()
        }
    }
}
