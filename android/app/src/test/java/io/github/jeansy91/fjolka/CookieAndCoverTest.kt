package io.github.jeansy91.fjolka

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Color
import android.graphics.RectF
import android.net.Uri
import android.os.ParcelFileDescriptor
import io.github.jeansy91.fjolka.covers.CoverProvider
import io.github.jeansy91.fjolka.covers.ThemeIcons
import io.github.jeansy91.fjolka.net.CookieSource
import io.github.jeansy91.fjolka.net.HealthCheck
import io.github.jeansy91.fjolka.ui.CrashLimit
import mockwebserver3.Dispatcher
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import mockwebserver3.RecordedRequest
import okio.Buffer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.GraphicsMode
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileNotFoundException
import kotlin.math.abs
import java.io.IOException

@RunWith(RobolectricTestRunner::class)
class CookieAndCoverTest {
    @get:Rule
    val app = Harness()

    @Test
    fun theCookieGoesToTheServerOnly() {
        val other = MockWebServer()
        other.start()
        try {
            val http = Fjolka.http(app.context)
            assertThrows(IOException::class.java) { http.open(other.url("/x").toString()) }
            app.server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest) =
                    MockResponse.Builder().code(302).addHeader("Location", other.url("/steal").toString()).build()
            }
            assertThrows(IOException::class.java) { http.open("${app.origin}/api/tracks/1/stream") }
            assertEquals(0, other.requestCount)
            assertEquals("fjolka_session=secret", app.server.takeRequest().headers["Cookie"])
        } finally {
            other.close()
        }
    }

    @Test
    fun aRenewedSessionCookieIsKept() {
        val http = Fjolka.http(app.context)
        var jar = "fjolka_session=secret"
        val stored = mutableListOf<Pair<String, String>>()
        http.cookies = object : CookieSource {
            override fun cookie(origin: String) = jar
            override fun store(origin: String, setCookie: String) {
                stored.add(origin to setCookie)
            }
        }
        var header = "fjolka_session=secret; Path=/; Max-Age=2592000; HttpOnly"
        var meanwhile: () -> Unit = {}
        app.server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                meanwhile()
                return MockResponse.Builder().addHeader("Set-Cookie", "other=1").addHeader("Set-Cookie", header).body("{}").build()
            }
        }
        http.open("${app.origin}/api/x").disconnect()
        assertEquals(listOf(app.origin to header), stored)
        // A removal is left to the page.
        header = "fjolka_session=; Path=/; Max-Age=0"
        http.open("${app.origin}/api/x").disconnect()
        // Somebody else signed in while the request was under way.
        header = "fjolka_session=secret; Path=/"
        meanwhile = { jar = "fjolka_session=new" }
        http.open("${app.origin}/api/x").disconnect()
        assertEquals(1, stored.size)
    }

    @Test
    fun aCrashingPageIsRestartedTwiceAMinute() {
        val limit = CrashLimit()
        assertTrue(limit.mayRestart(0))
        assertTrue(limit.mayRestart(1000))
        assertFalse(limit.mayRestart(2000))
        assertFalse(limit.mayRestart(59_999))
        assertTrue(limit.mayRestart(61_000))
    }

    @Test
    fun healthCheckAsksWithoutCookie() {
        app.answers["/api/health"] = """{"status":"ok"}"""
        assertEquals(app.origin, HealthCheck.origin(app.origin))
        assertNull(app.seen.single().cookie)
        app.answers["/api/health"] = "<html></html>"
        assertNull(HealthCheck.origin(app.origin))
    }

    @Test
    fun coversAreFetchedOnceAndOnlyNumbersAreAccepted() {
        val provider = Robolectric.buildContentProvider(CoverProvider::class.java).create("${BuildConfig.APPLICATION_ID}.covers").get()
        app.answers["/api/albums/3/cover"] = "picture"
        repeat(2) { provider.openFile(CoverProvider.uri(3, 2), "r").close() }
        assertEquals(listOf("/api/albums/3/cover?size=512&v=2"), app.seen.map { it.path })
        assertEquals("fjolka_session=secret", app.seen.single().cookie)

        val base = "content://${BuildConfig.APPLICATION_ID}.covers"
        listOf("3", "3/2/1", "3/x", "-3/2", "..%2F..%2Fdatabases/1", "%2E%2E/1", "3/2?size=64", "1111111111111111111/1").forEach {
            assertThrows(it, FileNotFoundException::class.java) { provider.openFile(Uri.parse("$base/$it"), "r") }
        }
        assertThrows(FileNotFoundException::class.java) { provider.openFile(CoverProvider.uri(3, 2), "rw") }
        assertThrows(FileNotFoundException::class.java) { provider.openFile(CoverProvider.uri(4, 1), "r") }
        assertEquals(2, app.seen.size)
    }

    private fun provider() =
        Robolectric.buildContentProvider(CoverProvider::class.java).create("${BuildConfig.APPLICATION_ID}.covers").get()

    private fun picture(color: Int): ByteArray {
        val bitmap = Bitmap.createBitmap(64, 64, Bitmap.Config.ARGB_8888).apply { eraseColor(color) }
        return ByteArrayOutputStream().also { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }.toByteArray()
    }

    private fun CoverProvider.bitmap(uri: Uri): Bitmap = openFile(uri, "r").use {
        BitmapFactory.decodeStream(ParcelFileDescriptor.AutoCloseInputStream(it.dup()))
    }

    // The pixels need real drawing.
    @GraphicsMode(GraphicsMode.Mode.NATIVE)
    @Test
    fun fourCoversBecomeOnePictureOrTheFirstThatIsThere() {
        val colors = listOf(Color.RED, Color.GREEN, Color.BLUE, Color.WHITE)
        var missing = true
        app.handler = { request ->
            val id = request.url.pathSegments[2].toInt()
            if (id == 4 && missing) {
                MockResponse.Builder().code(404).build()
            } else {
                MockResponse.Builder().body(Buffer().write(picture(colors[id - 1]))).build()
            }
        }
        val provider = provider()
        val uri = CoverProvider.collage((1L..4L).map { it to 2L })
        // One is missing: the first cover, and another try next time.
        assertEquals(64, provider.bitmap(uri).width)
        missing = false
        val collage = provider.bitmap(uri)
        assertEquals(512, collage.width)
        listOf(128 to 128, 384 to 128, 128 to 384, 384 to 384).zip(colors).forEach { (at, color) ->
            val pixel = collage.getPixel(at.first, at.second)
            listOf(Color.red(color) to Color.red(pixel), Color.green(color) to Color.green(pixel), Color.blue(color) to Color.blue(pixel))
                .forEach { (wanted, got) -> assertTrue("$at ${Integer.toHexString(pixel)}", abs(wanted - got) < 40) }
        }
        val asked = app.seen.size
        provider.bitmap(uri)
        assertEquals(asked, app.seen.size)
    }

    @Test
    fun photosAreFetchedAndTilesDrawn() {
        app.answers["/api/artists/7/image"] = "photo"
        val provider = provider()
        repeat(2) { provider.openFile(CoverProvider.artist(7, 3), "r").close() }
        assertEquals(listOf("/api/artists/7/image?size=512&v=3"), app.seen.map { it.path })
        for (uri in listOf(CoverProvider.mix(5, 12, "de"), CoverProvider.theme(0))) {
            assertEquals("image/png", provider.getType(uri))
            assertEquals(512, provider.bitmap(uri).width)
        }
        assertEquals(1, app.seen.size)

        val base = "content://${BuildConfig.APPLICATION_ID}.covers"
        listOf(
            "artist/7", "artist/x/1", "artist/7/1/2", "collage/1/2/3/4/5/6", "collage/1/2/3/4/5/6/7/8/9/1", "collage/1/2/3/4/5/6/7/x",
            "mix/6/1/de", "mix/1/0/de", "mix/1/100/de", "mix/1/1/fr", "mix/1/1", "mix/1/1/..%2F..", "theme/6", "theme", "theme/1/2",
            "other/1", "theme/1?x=1", "artist/..%2F1/2",
        ).forEach { assertThrows(it, FileNotFoundException::class.java) { provider.openFile(Uri.parse("$base/$it"), "r") } }
        assertThrows(FileNotFoundException::class.java) { provider.openFile(CoverProvider.theme(1), "w") }
        assertEquals(1, app.seen.size)
    }

    @GraphicsMode(GraphicsMode.Mode.NATIVE)
    @Test
    fun aThemeTileShowsItsIconAndOnlyKnownNamesAreAccepted() {
        val provider = provider()
        val plain = provider.bitmap(CoverProvider.theme(2))
        val piano = provider.bitmap(CoverProvider.theme(2, "piano"))
        assertEquals("content://${BuildConfig.APPLICATION_ID}.covers/theme/2/piano", CoverProvider.theme(2, "piano").toString())
        assertEquals("image/png", provider.getType(CoverProvider.theme(2, "piano")))
        assertEquals(512, piano.width)
        assertFalse(piano.sameAs(plain))
        assertFalse(piano.sameAs(provider.bitmap(CoverProvider.theme(2, "baby"))))
        // The same background, and nothing drawn at the edge.
        assertEquals(plain.getPixel(0, 0), piano.getPixel(0, 0))

        // A newer server may know more icons.
        for (icon in listOf(null, "", "unicorn", "../piano")) {
            assertEquals(CoverProvider.theme(2), CoverProvider.theme(2, icon))
        }
        val base = "content://${BuildConfig.APPLICATION_ID}.covers"
        listOf("theme/2/unicorn", "theme/2/Piano", "theme/2/piano/x", "theme/6/piano", "theme/piano", "theme/2/..%2Fpiano", "theme/2/piano?x=1")
            .forEach { assertThrows(it, FileNotFoundException::class.java) { provider.openFile(Uri.parse("$base/$it"), "r") } }
        assertEquals(0, app.seen.size)
    }

    // Parsing and bounds need real graphics.
    @GraphicsMode(GraphicsMode.Mode.NATIVE)
    @Test
    fun theIconsAreThoseOfTheWebApp() {
        // Tests run in the module's directory, android/app.
        val web = File("../../web/src/lib/themeIcons.ts").readText()
        val body = web.substringAfter("const paths = {").substringBefore("} as const;")
        val entries = Regex("""^ {2}"?([a-z0-9-]+)"?: "([^"]*)",$""", RegexOption.MULTILINE).findAll(body)
            .map { it.groupValues[1] to it.groupValues[2] }.toList()
        assertEquals(entries, ThemeIcons.PATHS.toList())

        for (name in ThemeIcons.PATHS.keys) {
            val bounds = RectF()
            @Suppress("DEPRECATION")
            requireNotNull(ThemeIcons.path(name)).computeBounds(bounds, true)
            assertTrue("$name $bounds", bounds.width() > 0 && bounds.height() > 0)
            assertTrue("$name $bounds", bounds.left >= 0 && bounds.top >= 0 && bounds.right <= 24 && bounds.bottom <= 24)
        }
        assertNull(ThemeIcons.path("unicorn"))
    }
}
