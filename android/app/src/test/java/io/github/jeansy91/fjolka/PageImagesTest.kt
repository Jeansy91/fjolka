package io.github.jeansy91.fjolka

import android.webkit.WebResourceResponse
import io.github.jeansy91.fjolka.covers.PageImages
import mockwebserver3.MockResponse
import mockwebserver3.SocketEffect
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import java.io.File
import java.io.IOException
import java.util.concurrent.Executor

/** The store of the page's covers and artist images. */
@RunWith(RobolectricTestRunner::class)
class PageImagesTest {
    @get:Rule
    val app = Harness()

    private val images get() = Fjolka.pageImages(app.context)
    private val dir get() = File(app.context.cacheDir, "pageimages")

    private var picture = "picture"
    private var cacheControl = "private, max-age=31536000, immutable"
    private var etag = "\"1\""

    private fun serve() {
        app.handler = { request ->
            when {
                !request.url.encodedPath.endsWith("/cover") && !request.url.encodedPath.endsWith("/image") -> null
                request.headers["If-None-Match"] == etag -> MockResponse.Builder().code(304).build()
                else -> image(picture)
            }
        }
    }

    private fun image(body: String) = MockResponse.Builder().addHeader("Content-Type", "image/webp")
        .addHeader("Cache-Control", cacheControl).addHeader("ETag", etag).body(body).build()

    private fun cover(v: Long = 1, id: Long = 3) = "${app.origin}/api/albums/$id/cover?size=256&v=$v"

    private fun ask(url: String, from: PageImages = images) = from.intercept("GET", url, emptyMap())!!

    private fun WebResourceResponse.text() = data.use { it.readBytes().decodeToString() }

    private fun stored() = dir.listFiles().orEmpty().filter { !it.name.endsWith(".meta") && !it.name.startsWith("part") }

    private fun age() = dir.listFiles()!!.forEach { it.setLastModified(System.currentTimeMillis() - 2 * 86_400_000L) }

    @Test
    fun aStoredImageComesWithoutARequest() {
        serve()
        val first = ask(cover())
        // Nothing is asked before the WebView reads.
        assertEquals(0, app.seen.size)
        assertEquals("picture", first.text())
        assertEquals("fjolka_session=secret", app.seen.single().cookie)
        val again = ask(cover())
        assertEquals("picture", again.text())
        assertEquals("image/webp", again.mimeType)
        assertTrue("immutable" in again.responseHeaders["Cache-Control"]!!)
        // Either order of the query; an artist is something else.
        assertEquals("picture", ask("${app.origin}/api/albums/3/cover?v=1&size=256").text())
        assertEquals(1, app.seen.size)
        assertEquals("picture", ask("${app.origin}/api/artists/3/image?size=256&v=1").text())
        assertEquals(2, app.seen.size)
        picture = "other"
        assertEquals("other", ask(cover(v = 2)).text())
        assertEquals(3, app.seen.size)
    }

    @Test
    fun aFileTheSystemRemovedIsAMiss() {
        serve()
        ask(cover()).text()
        dir.deleteRecursively()
        assertEquals("picture", ask(cover()).text())
        assertEquals("picture", ask(cover()).text())
        assertEquals(2, app.seen.size)
    }

    @Test
    fun otherRequestsAreLeftToTheWebView() {
        val o = app.origin
        for (url in listOf(
            "https://elsewhere.example/api/albums/3/cover?size=256&v=1", "$o/api/albums/3/cover", "$o/api/albums/3/cover?size=256",
            "$o/api/albums/3/cover?v=1", "$o/api/albums/3/cover?size=100&v=1", "$o/api/albums/3/cover?size=256&v=1&x=1",
            "$o/api/albums/3/cover?size=256&v=1&v=2", "$o/api/albums/3/cover?size=256&v=a", "$o/api/albums/x/cover?size=256&v=1",
            "$o/api/albums/3/image?size=256&v=1", "$o/api/artists/3/cover?size=256&v=1", "$o/api/albums/3/cover/?size=256&v=1",
            "$o/api/albums/%33/cover?size=256&v=1", "$o/api/tracks/1/stream", "$o/",
        )) {
            assertNull(url, images.intercept("GET", url, emptyMap()))
        }
        assertNull(images.intercept("HEAD", cover(), emptyMap()))
        assertNull(images.intercept("GET", cover(), mapOf("range" to "bytes=0-")))
    }

    @Test
    fun onlyAWholeImageIsStored() {
        val bad = listOf(
            MockResponse.Builder().code(404).build(),
            MockResponse.Builder().code(500).build(),
            MockResponse.Builder().addHeader("Content-Type", "text/html").body("<p>sign in</p>").build(),
            // Less than announced.
            image("picture").newBuilder().setHeader("Content-Length", "100")
                .onResponseEnd(SocketEffect.ShutdownConnection).build(),
        )
        for (answer in bad) {
            app.handler = { answer }
            assertThrows(IOException::class.java) { ask(cover()).text() }
            assertEquals(emptyList<File>(), stored())
        }
        // The WebView may ask for the size first.
        app.handler = { MockResponse.Builder().code(404).build() }
        assertThrows(IOException::class.java) { ask(cover()).data.available() }
        // Closed before the end.
        serve()
        ask(cover()).data.use { it.read() }
        assertEquals(emptyList<File>(), stored())
        // Never read at all.
        val before = app.seen.size
        ask(cover()).data.close()
        assertEquals(before, app.seen.size)
    }

    @Test
    fun twoLoadTheSameImageAtOnce() {
        serve()
        val one = ask(cover()).data
        val two = ask(cover()).data
        one.read()
        two.read()
        assertEquals("icture", one.readBytes().decodeToString())
        assertEquals("icture", two.readBytes().decodeToString())
        one.close()
        two.close()
        assertEquals("picture", stored().single().readText())
    }

    @Test
    fun anImageThatMayChangeIsAskedForAgainAfterADay() {
        cacheControl = "private, max-age=86400"
        serve()
        ask(cover()).text()
        assertEquals("private, max-age=86400", ask(cover()).also { it.text() }.responseHeaders["Cache-Control"])
        assertEquals(1, app.seen.size)

        // Still the same: fresh for another day.
        age()
        assertEquals("picture", ask(cover()).text())
        app.await("304") { dir.listFiles()!!.single { it.name.endsWith(".meta") }.lastModified() > System.currentTimeMillis() - 60_000 }
        assertEquals(2, app.seen.size)
        ask(cover()).text()
        assertEquals(2, app.seen.size)

        // Changed: shown as it was, the new one from then on.
        picture = "changed"
        etag = "\"2\""
        age()
        assertEquals("picture", ask(cover()).text())
        app.await("replaced") { stored().single().readText() == "changed" }
        assertEquals("changed", ask(cover()).text())
        assertEquals(3, app.seen.size)

        // Trouble keeps it, gone on the server removes it.
        age()
        app.handler = { MockResponse.Builder().code(500).build() }
        assertEquals("changed", ask(cover()).text())
        app.await("asked") { app.seen.size == 4 }
        assertEquals("changed", ask(cover()).text())
        app.handler = { MockResponse.Builder().code(404).build() }
        app.await("removed") {
            if (stored().isNotEmpty()) ask(cover()).data.close()
            stored().isEmpty()
        }
    }

    @Test
    fun theRevalidationSendsTheETag() {
        cacheControl = "private, max-age=86400"
        var sent: String? = null
        serve()
        ask(cover()).text()
        app.handler = {
            sent = it.headers["If-None-Match"]
            MockResponse.Builder().code(304).build()
        }
        age()
        ask(cover()).text()
        app.await("asked") { sent != null }
        assertEquals("\"1\"", sent)
    }

    @Test
    fun theLeastRecentlyUsedGoFirst() {
        serve()
        picture = "x".repeat(300)
        fun create() = PageImages(dir, Fjolka.http(app.context), { app.origin }, { false }, Executor { it.run() }, limit = 1000)
        val small = create()
        for (id in 1L..3L) ask(cover(id = id), small).text()
        ask(cover(id = 1), small).text()
        ask(cover(id = 4), small).text()
        assertEquals(3, stored().size)
        assertEquals(4, app.seen.size)
        for (id in listOf(1L, 3L, 4L)) ask(cover(id = id), small).text()
        assertEquals(4, app.seen.size)
        ask(cover(id = 2), small).text()
        assertEquals(5, app.seen.size)

        // A new process reads the order from the files.
        stored().forEach { it.setLastModified(System.currentTimeMillis() - 60_000) }
        val next = create()
        ask(cover(id = 2), next).text()
        ask(cover(id = 5), next).text()
        assertEquals(6, app.seen.size)
        assertEquals(3, stored().size)
        ask(cover(id = 2), next).text()
        assertEquals(6, app.seen.size)
    }

    @Test
    fun signingOutClearsAlsoWhatIsBeingLoaded() {
        serve()
        app.controller
        ask(cover(id = 1)).text()
        val running = ask(cover(id = 2)).data
        running.read()
        app.command("stop") { put("forget", true) }
        assertEquals("icture", running.readBytes().decodeToString())
        running.close()
        assertEquals(emptyList<File>(), stored())
        assertNull(images.stored(1, 1))
        ask(cover(id = 1)).text()
        assertEquals(3, app.seen.count { "/cover" in it.path })
        assertEquals(1, stored().size)
    }

    @Test
    fun anotherServerClears() {
        serve()
        app.controller
        ask(cover()).text()
        app.controller.reset()
        assertEquals(emptyList<File>(), stored())
    }

    @Test
    fun offlineAStoredCoverStandsIn() {
        serve()
        assertNull(Fjolka.offlineServer(app.context).handle("GET", "/api/albums/3/cover", "size=64&v=1").takeIf { it.status == 200 })
        ask(cover()).text()
        assertNotNull(images.stored(3, 1))
        val answer = Fjolka.offlineServer(app.context).handle("GET", "/api/albums/3/cover", "size=64&v=1")
        assertEquals("picture", answer.body.decodeToString())
    }
}
