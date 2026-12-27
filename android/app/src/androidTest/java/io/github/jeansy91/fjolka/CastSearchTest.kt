package io.github.jeansy91.fjolka

import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.os.SystemClock
import android.util.Log
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import io.github.jeansy91.fjolka.cast.CastSearch
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import java.net.Inet4Address
import java.net.InetAddress
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/** What only a real NsdManager shows: that the search finds what is announced, here by this device itself. */
@RunWith(AndroidJUnit4::class)
class CastSearchTest {
    private val instrumentation = InstrumentationRegistry.getInstrumentation()
    private val app = instrumentation.targetContext
    private val nsd = app.getSystemService(NsdManager::class.java)
    private val registered = mutableListOf<Registration>()
    private val messages = CopyOnWriteArrayList<JSONObject>()
    private var started = 0L
    private lateinit var search: CastSearch

    @Before
    fun setUp() {
        instrumentation.runOnMainSync {
            search = CastSearch(app) {
                Log.i(TAG, "after ${SystemClock.elapsedRealtime() - started} ms: $it")
                messages.add(JSONObject(it))
            }
        }
        register("Fjolka-test-kitchen", 8009, "aaaa-1111", "Test Kitchen", "Nest Mini", "2052")
        register("Fjolka-test-living", 8009, "bbbb2222", "Test Living Room", "Chromecast", "4101")
        register("Fjolka-test-group", 42_000, "cccc3333", "Test Group", "Google Cast Group", "2084")
    }

    @After
    fun tearDown() {
        instrumentation.runOnMainSync { search.stop() }
        for (registration in registered) {
            nsd.unregisterService(registration)
            if (!registration.gone.await(10, TimeUnit.SECONDS)) Log.w(TAG, "a service stayed registered")
        }
    }

    @Test
    fun findsTheDevicesTwiceInARow() {
        // The second one directly after the first.
        repeat(2) {
            start()
            awaitDone()
            assertFound()
        }
    }

    @Test
    fun stoppingSaysThatItIsDone() {
        start()
        SystemClock.sleep(500)
        instrumentation.runOnMainSync { search.stop() }
        // Sent by stop itself.
        assertEndsOnce()
        val count = messages.size
        SystemClock.sleep(QUIET_MS)
        assertEquals("nothing follows the last message", count, messages.size)
    }

    private fun start() {
        messages.clear()
        started = SystemClock.elapsedRealtime()
        instrumentation.runOnMainSync { search.start() }
    }

    private fun awaitDone() {
        while (messages.none { it.getBoolean("done") }) {
            assertTrue("the search didn't end", SystemClock.elapsedRealtime() - started < 15_000)
            SystemClock.sleep(50)
        }
        Log.i(TAG, "done after ${SystemClock.elapsedRealtime() - started} ms")
        SystemClock.sleep(QUIET_MS)
    }

    private fun assertEndsOnce() {
        assertEquals("one last message: $messages", 1, messages.count { it.getBoolean("done") })
        assertTrue("it comes last: $messages", messages.last().getBoolean("done"))
    }

    private fun assertFound() {
        assertEndsOnce()
        for (message in messages) assertEquals("castDevices", message.getString("type"))
        val devices = messages.last().getJSONArray("devices").let { list -> List(list.length()) { list.getJSONObject(it) } }
        // Each once, and the group not at all. Others on the network don't matter.
        val ours = devices.filter { it.getString("id") in listOf("aaaa1111", "bbbb2222", "cccc3333") }
        assertEquals("$devices", listOf("aaaa1111", "bbbb2222"), ours.map { it.getString("id") }.sorted())
        val byId = ours.associateBy { it.getString("id") }
        fun about(id: String) = listOf("name", "model", "kind").map { byId.getValue(id).getString(it) }
        assertEquals(listOf("Test Kitchen", "Nest Mini", "audio"), about("aaaa1111"))
        assertEquals(listOf("Test Living Room", "Chromecast", "video"), about("bbbb2222"))
        for (device in ours) {
            // An address, so nothing is looked up.
            val host = InetAddress.getByName(device.getString("host"))
            assertTrue("$device", host is Inet4Address && host.isSiteLocalAddress)
        }
    }

    private fun register(name: String, port: Int, id: String, friendly: String, model: String, capabilities: String) {
        val info = NsdServiceInfo().apply {
            serviceName = name
            serviceType = "_googlecast._tcp"
            setPort(port)
            setAttribute("id", id)
            setAttribute("fn", friendly)
            setAttribute("md", model)
            setAttribute("ca", capabilities)
        }
        val registration = Registration()
        val from = SystemClock.elapsedRealtime()
        nsd.registerService(info, NsdManager.PROTOCOL_DNS_SD, registration)
        assertTrue("$name wasn't registered", registration.done.await(20, TimeUnit.SECONDS))
        assertEquals("registering $name failed", 0, registration.error)
        registered.add(registration)
        Log.i(TAG, "registered $name after ${SystemClock.elapsedRealtime() - from} ms")
    }

    private class Registration : NsdManager.RegistrationListener {
        val done = CountDownLatch(1)
        val gone = CountDownLatch(1)

        @Volatile
        var error = 0

        override fun onServiceRegistered(info: NsdServiceInfo) = done.countDown()

        override fun onRegistrationFailed(info: NsdServiceInfo, errorCode: Int) {
            error = errorCode
            done.countDown()
        }

        override fun onServiceUnregistered(info: NsdServiceInfo) = gone.countDown()

        override fun onUnregistrationFailed(info: NsdServiceInfo, errorCode: Int) = gone.countDown()
    }

    private companion object {
        const val TAG = "CastSearchTest"
        const val QUIET_MS = 1_000L
    }
}
