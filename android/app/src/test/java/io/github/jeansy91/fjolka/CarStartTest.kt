package io.github.jeansy91.fjolka

import io.github.jeansy91.fjolka.service.CarAutoplay
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner

/** [CarAutoplay] with the real player, and what the page says about it. */
@RunWith(RobolectricTestRunner::class)
class CarStartTest {
    @get:Rule
    val app = Harness()

    private fun projecting() {
        Fjolka.carConnection = { CarAutoplay.PROJECTION }
        Fjolka.otherAudio = { false }
    }

    private fun connect() {
        projecting()
        Fjolka.carAutoplay(app.context).connected()
        app.idle()
    }

    @Test
    fun theStoredQueuePlays() {
        app.hello()
        app.queue(listOf(1, 2))
        connect()
        assertEquals(true, app.controller.player.playWhenReady)
    }

    @Test
    fun withNothingStoredTheDiscoveryMixPlays() {
        app.answers["/api/mixes"] = """{"items":[{"id":2,"kind":"discovery"}]}"""
        app.answers["/api/mixes/2"] = """{"id":2,"tracks":[{"track":${Harness.track(21)}}]}"""
        app.hello()
        connect()
        app.await("the mix") { app.controller.player.playWhenReady && app.controller.entries.size == 1 }
    }

    @Test
    fun thePageSwitchesItOff() {
        app.hello()
        assertEquals(true, app.state().getBoolean("carAutoplay"))
        app.say(org.json.JSONObject().put("type", "car").put("autoplay", false))
        app.queue(listOf(1))
        connect()
        assertEquals(false, app.controller.player.playWhenReady)
        app.hello()
        assertEquals(false, app.state().getBoolean("carAutoplay"))
    }

    @Test
    fun thePagesOrderIsKeptForTheButton() {
        app.hello()
        app.command("queue") {
            put("tracks", org.json.JSONArray(listOf(Harness.track(2), Harness.track(1))))
            put("keys", org.json.JSONArray(listOf(2, 1)))
            put("index", 0)
            put("context", "album:3")
            put("original", org.json.JSONArray(listOf(1, 2)))
        }
        app.controller.toggleShuffle()
        app.idle()
        assertEquals(listOf(1L, 2L), app.controller.entries.map { it.key })
        assertEquals(1, app.controller.currentIndex)
    }

    private fun reconnect() {
        Fjolka.carConnection = { 0 }
        Fjolka.carAutoplay(app.context).connectionChanged()
        app.controller.player.playWhenReady = false
        Fjolka.carConnection = { CarAutoplay.PROJECTION }
        Fjolka.autoAttached = { true }
        Fjolka.carAutoplay(app.context).connectionChanged()
        app.idle()
    }

    @Test
    fun onlyTheListenersOwnPlayLiftsAPause() {
        app.hello()
        app.queue(listOf(1, 2))
        connect()
        // Paused long before the drive ends.
        app.command("pause")
        app.time += 60_000
        reconnect()
        assertEquals(false, app.controller.player.playWhenReady)
        app.command("play")
        app.command("pause")
        app.command("play")
        reconnect()
        assertEquals(true, app.controller.player.playWhenReady)
    }
}
