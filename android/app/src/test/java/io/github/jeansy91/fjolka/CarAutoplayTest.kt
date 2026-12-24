package io.github.jeansy91.fjolka

import io.github.jeansy91.fjolka.service.CarAutoplay
import org.junit.Assert.assertEquals
import org.junit.Test

class CarAutoplayTest {
    private var now = 0L
    private val timers = mutableListOf<Pair<Long, () -> Unit>>()

    private val car = object : CarAutoplay.Car {
        var state: Int? = CarAutoplay.PROJECTION
        var audio = false
        var enabled = true
        var setUp = true
        override fun connection() = state
        override fun otherAudio() = audio
        override fun enabled() = enabled
        override fun setUp() = setUp
        override fun autoAttached() = true
    }

    private val player = object : CarAutoplay.Playback {
        override var wanted = false
        override var hasQueue = true
        var resumed = 0
        var fresh = 0
        var allowed: () -> Boolean = { false }
        override fun resume() {
            resumed++
            wanted = true
        }
        override fun startFresh(allowed: () -> Boolean) {
            fresh++
            this.allowed = allowed
        }
    }

    private val autoplay = CarAutoplay({ now }, { delay, action -> timers.add(now + delay to action) }, car, player) {}

    private fun pass(ms: Long) {
        val end = now + ms
        while (true) {
            val next = timers.filter { it.first <= end }.minByOrNull { it.first } ?: break
            timers.remove(next)
            now = next.first
            next.second()
        }
        now = end
    }

    private fun interrupt() {
        player.wanted = false
        autoplay.interrupted("audio focus lost")
        pass(2_000)
    }

    private fun fail(code: String = "offline") {
        player.wanted = false
        autoplay.failed(code)
    }

    @Test
    fun startsOncePerDrive() {
        autoplay.connected()
        assertEquals(1, player.resumed)
        player.wanted = false
        autoplay.connected()
        autoplay.connectionChanged()
        assertEquals(1, player.resumed)
        // The next drive.
        car.state = 0
        autoplay.connectionChanged()
        car.state = CarAutoplay.PROJECTION
        autoplay.connectionChanged()
        assertEquals(2, player.resumed)
    }

    @Test
    fun aDriveThatEndedUnnoticedIsNoticedOnTheNextConnect() {
        autoplay.connected()
        player.wanted = false
        car.state = 0
        autoplay.connected()
        car.state = CarAutoplay.PROJECTION
        pass(1_000)
        assertEquals(2, player.resumed)
    }

    @Test
    fun waitsForTheProjection() {
        car.state = 0
        autoplay.connected()
        pass(15_000)
        assertEquals(0, player.resumed)
        car.state = CarAutoplay.PROJECTION
        pass(1_000)
        assertEquals(1, player.resumed)
    }

    @Test
    fun givesUpWaitingAndNeverStartsOnAutomotive() {
        car.state = 1
        autoplay.connected()
        pass(30_000)
        assertEquals(0, player.resumed)
        assertEquals(0, timers.size)
    }

    private fun refused(change: () -> Unit) {
        change()
        autoplay.connected()
        pass(30_000)
        assertEquals(0, player.resumed + player.fresh)
    }

    @Test
    fun notWhenSwitchedOff() = refused { car.enabled = false }

    @Test
    fun notWithoutSetUp() = refused { car.setUp = false }

    @Test
    fun notWhilePlaying() = refused { player.wanted = true }

    @Test
    fun notOverOtherAudio() = refused { car.audio = true }

    @Test
    fun notAfterAPauseWhileWaiting() = refused {
        car.state = 0
        autoplay.connected()
        autoplay.pausedByListener()
        car.state = CarAutoplay.PROJECTION
    }

    @Test
    fun nothingStoredStartsAMix() {
        player.hasQueue = false
        autoplay.connected()
        assertEquals(1, player.fresh)
        assertEquals(true, player.allowed())
        autoplay.pausedByListener()
        assertEquals(false, player.allowed())
    }

    @Test
    fun triesAgainThreeTimesWhenTheCarTakesTheFocus() {
        autoplay.connected()
        repeat(5) { interrupt() }
        assertEquals(1 + CarAutoplay.MAX_RETRIES, player.resumed)
    }

    @Test
    fun notAfterTheFirstMinute() {
        autoplay.connected()
        pass(61_000)
        interrupt()
        assertEquals(1, player.resumed)
    }

    @Test
    fun notAgainstTheListenerOrOtherAudio() {
        autoplay.connected()
        car.audio = true
        interrupt()
        car.audio = false
        autoplay.pausedByListener()
        interrupt()
        assertEquals(1, player.resumed)
    }

    @Test
    fun waitsForTheNetworkForTwoMinutes() {
        autoplay.connected()
        fail()
        autoplay.online()
        assertEquals(2, player.resumed)
        fail()
        pass(10_000)
        assertEquals(3, player.resumed)
        pass(110_000)
        fail()
        pass(20_000)
        autoplay.online()
        assertEquals(3, player.resumed)
    }

    @Test
    fun aSignedOutErrorIsNotRetried() {
        autoplay.connected()
        fail("unauthorized")
        pass(20_000)
        assertEquals(1, player.resumed)
    }

    @Test
    fun musicThatPlaysAlreadyIsProtectedToo() {
        player.wanted = true
        autoplay.connected()
        interrupt()
        assertEquals(1, player.resumed)
        pass(60_000)
        interrupt()
        assertEquals(1, player.resumed)
    }

    @Test
    fun switchedOffNothingIsResumed() {
        car.enabled = false
        player.wanted = true
        autoplay.connected()
        interrupt()
        assertEquals(0, player.resumed)
    }

    @Test
    fun theMinuteCountsFromALaterStart() {
        autoplay.connected()
        fail()
        pass(65_000) // the retry started 10 s after the drive began
        assertEquals(2, player.resumed)
        interrupt()
        assertEquals(3, player.resumed)
    }

    private fun drive(on: Boolean) {
        car.state = if (on) CarAutoplay.PROJECTION else 0
        autoplay.connectionChanged()
        if (!on) player.wanted = false
    }

    /** Pauses, ends the drive `later` and starts the next one `gap` after that. */
    private fun pauseAndReconnect(later: Long, gap: Long) {
        autoplay.connected()
        player.wanted = false
        autoplay.pausedByListener()
        pass(later)
        drive(on = false)
        pass(gap)
        drive(on = true)
    }

    @Test
    fun aPauseHoldsOverAShortDrop() {
        pauseAndReconnect(later = 60_000, gap = 4 * 60_000)
        assertEquals(1, player.resumed)
        // And over another one.
        drive(on = false)
        drive(on = true)
        assertEquals(1, player.resumed)
    }

    @Test
    fun aPauseIsForgottenAfterFiveMinutes() {
        pauseAndReconnect(later = 60_000, gap = 5 * 60_000)
        assertEquals(2, player.resumed)
    }

    @Test
    fun aPauseWhileDisconnectingDoesNotCount() {
        pauseAndReconnect(later = 9_000, gap = 1_000)
        assertEquals(2, player.resumed)
    }

    @Test
    fun anOldPauseOfADriveThatEndedUnnoticedIsForgotten() {
        autoplay.connected()
        player.wanted = false
        autoplay.pausedByListener()
        pass(8 * 3_600_000)
        car.state = 0
        autoplay.connected()
        car.state = CarAutoplay.PROJECTION
        pass(1_000)
        assertEquals(2, player.resumed)
    }

    @Test
    fun playingAgainLiftsThePause() {
        autoplay.connected()
        autoplay.pausedByListener()
        autoplay.playedByListener()
        interrupt()
        assertEquals(2, player.resumed)
        player.wanted = false
        drive(on = false)
        drive(on = true)
        assertEquals(3, player.resumed)
    }

    @Test
    fun playingBetweenTwoDrivesLiftsThePause() {
        autoplay.connected()
        player.wanted = false
        autoplay.pausedByListener()
        pass(60_000)
        drive(on = false)
        autoplay.playedByListener()
        drive(on = true)
        assertEquals(2, player.resumed)
    }
}
