package io.github.jeansy91.fjolka

import android.net.Uri
import io.github.jeansy91.fjolka.covers.CoverProvider
import io.github.jeansy91.fjolka.net.CookieSource
import io.github.jeansy91.fjolka.net.HealthCheck
import io.github.jeansy91.fjolka.ui.CrashLimit
import mockwebserver3.Dispatcher
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import mockwebserver3.RecordedRequest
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
import java.io.FileNotFoundException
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
}
