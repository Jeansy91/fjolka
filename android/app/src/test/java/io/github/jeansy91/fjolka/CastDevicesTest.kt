package io.github.jeansy91.fjolka

import io.github.jeansy91.fjolka.bridge.PageMessage
import io.github.jeansy91.fjolka.cast.CastDevice
import io.github.jeansy91.fjolka.cast.CastFinds
import io.github.jeansy91.fjolka.cast.castDevice
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import java.net.InetAddress

// Robolectric for org.json.
@RunWith(RobolectricTestRunner::class)
class CastDevicesTest {
    private fun address(text: String) = InetAddress.getByName(text)

    private fun txt(vararg entries: Pair<String, String>) = entries.associate { it.first to it.second.toByteArray() }

    private fun device(
        name: String = "Chromecast-abc",
        attributes: Map<String, ByteArray?> = txt("id" to "AB-12-cd", "fn" to "Kitchen", "md" to "Nest Mini", "ca" to "2052"),
        addresses: List<InetAddress> = listOf(address("192.168.1.20")),
        port: Int = 8009,
    ) = castDevice(name, attributes, addresses, port)

    @Test
    fun `the TXT record is read like on the server`() {
        assertEquals(CastDevice("ab12cd", "Kitchen", "Nest Mini", "audio", "192.168.1.20"), device())
    }

    @Test
    fun `the service name stands in for a missing id and name`() {
        val found = device(name = "Chromecast-AB12", attributes = mapOf("id" to null))!!
        assertEquals("chromecastab12", found.id)
        assertEquals("Chromecast-AB12", found.name)
        assertEquals("", found.model)
        assertNull(device(name = "Wohnzimmer Küche", attributes = emptyMap()))
        assertNull(device(name = "x".repeat(65), attributes = emptyMap()))
    }

    @Test
    fun `the kind follows the capability bits`() {
        fun kind(ca: String) = device(attributes = txt("id" to "a", "ca" to ca))!!.kind
        assertEquals("video", kind("4101"))
        assertEquals("audio", kind("2052"))
        assertEquals("group", kind("36"))
        assertEquals("video", kind(""))
        assertEquals("video", kind("junk"))
    }

    @Test
    fun `only port 8009 on a private IPv4 address counts`() {
        assertNull(device(port = 32_123))
        assertNull(device(addresses = emptyList()))
        assertNull(device(addresses = listOf(address("fe80::1"), address("8.8.8.8"), address("169.254.1.1"), address("127.0.0.1"))))
        assertEquals("10.0.0.5", device(addresses = listOf(address("fd00::5"), address("10.0.0.5")))!!.host)
        assertEquals("172.16.3.4", device(addresses = listOf(address("172.16.3.4")))!!.host)
    }

    @Test
    fun `names are cleaned and cut`() {
        val found = device(attributes = txt("id" to "a", "fn" to "  Bad\u0007\u202e room\n ", "md" to "m".repeat(300)))!!
        assertEquals("Bad room", found.name)
        assertEquals(100, found.model.length)
    }

    @Test
    fun `each device once and at most 32`() {
        val finds = CastFinds()
        val first = device()!!
        assertTrue(finds.add(first))
        assertFalse(finds.add(first.copy(host = "192.168.1.21")))
        repeat(40) { finds.add(first.copy(id = "d$it")) }
        val devices = finds.message(true).getJSONArray("devices")
        assertEquals(32, devices.length())
        assertEquals("192.168.1.20", devices.getJSONObject(0).getString("host"))
    }

    @Test
    fun `the message for the page`() {
        val finds = CastFinds()
        finds.add(device()!!)
        val message = finds.message(false)
        assertEquals("castDevices", message.getString("type"))
        assertFalse(message.getBoolean("done"))
        val d = message.getJSONArray("devices").getJSONObject(0)
        assertEquals(
            listOf("ab12cd", "Kitchen", "Nest Mini", "audio", "192.168.1.20"),
            listOf("id", "name", "model", "kind", "host").map(d::getString),
        )
    }

    @Test
    fun `the page asks for a search`() {
        assertEquals(PageMessage.CastSearch, PageMessage.parse("""{"type":"castSearch"}"""))
    }
}
