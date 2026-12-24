package io.github.jeansy91.fjolka

import io.github.jeansy91.fjolka.net.ServerAddress
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ServerAddressTest {
    private fun candidates(input: String) = ServerAddress.candidates(input)

    @Test
    fun namesAreTriedWithHttpsFirst() {
        assertEquals(listOf("https://music.example.org", "http://music.example.org"), candidates(" Music.Example.org/ "))
    }

    @Test
    fun homeAddressesAreTriedWithHttpFirst() {
        assertEquals(listOf("http://192.168.1.10:8090", "https://192.168.1.10:8090"), candidates("192.168.1.10:8090"))
        assertEquals("http://10.0.0.2", candidates("10.0.0.2").first())
        assertEquals("http://localhost", candidates("localhost").first())
        assertEquals("http://nas:8090", candidates("nas:8090").first())
        assertEquals("http://[fe80::1]", candidates("fe80::1").first())
    }

    @Test
    fun aSchemeIsKeptAndDefaultPortsAreDropped() {
        assertEquals(listOf("https://music.example.org"), candidates("HTTPS://music.example.org:443/"))
        assertEquals(listOf("http://music.example.org:8080"), candidates("http://music.example.org:8080"))
        assertEquals(listOf("https://xn--mller-kva.example"), candidates("https://müller.example"))
    }

    @Test
    fun anythingButAnOriginIsRejected() {
        listOf(
            "", "  ", "music.example.org/fjolka", "https://a.example/x", "https://a.example/?q=1",
            "https://user@a.example", "ftp://a.example", "file:///etc/passwd", "a b", "https://",
        ).forEach { assertEquals(it, emptyList<String>(), candidates(it)) }
    }

    @Test
    fun sameOriginMeansSchemeHostAndPort() {
        val origin = "https://a.example"
        assertTrue(ServerAddress.sameOrigin("https://a.example:443/api/x?y=1", origin))
        assertFalse(ServerAddress.sameOrigin("http://a.example/", origin))
        assertFalse(ServerAddress.sameOrigin("https://a.example:444/", origin))
        assertFalse(ServerAddress.sameOrigin("https://a.example.evil.test/", origin))
        assertFalse(ServerAddress.sameOrigin("https://a.example@evil.test/", origin))
        assertFalse(ServerAddress.sameOrigin("https://evil.test\\@a.example/", origin))
    }
}
