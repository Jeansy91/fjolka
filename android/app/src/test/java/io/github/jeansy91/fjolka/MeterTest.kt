package io.github.jeansy91.fjolka

import io.github.jeansy91.fjolka.downloads.Meter
import io.github.jeansy91.fjolka.downloads.Meter.Snapshot
import org.junit.Assert.assertEquals
import org.junit.Test

/** How fast the downloads come in. */
class MeterTest {
    private var time = 5_000L
    private val meter = Meter { time }

    @Test
    fun theSpeedIsAnAverageOverTheLastTenSeconds() {
        assertEquals(Snapshot(0, 0, 0), meter.snapshot())
        val song = meter.begin()
        song.add(1000)
        // The first bytes are no burst.
        assertEquals(Snapshot(1, 1000, 1000), meter.snapshot())
        repeat(19) {
            time += 1000
            song.add(1000)
        }
        assertEquals(Snapshot(1, 20_000, 1000), meter.snapshot())
        time += 5000
        assertEquals(500, meter.snapshot().speed)
        time += 5000
        assertEquals(Snapshot(1, 20_000, 0), meter.snapshot())
    }

    @Test
    fun aSongThatIsDoneChangesNothingAboutTheSpeed() {
        val one = meter.begin()
        val two = meter.begin()
        time += 2000
        one.add(4000)
        two.add(2000)
        assertEquals(Snapshot(2, 6000, 3000), meter.snapshot())
        one.end()
        assertEquals(Snapshot(1, 2000, 3000), meter.snapshot())
        two.end()
        assertEquals(Snapshot(0, 0, 3000), meter.snapshot())
        // The next run starts from nothing.
        time += 60_000
        val three = meter.begin()
        time += 2000
        three.add(1000)
        assertEquals(Snapshot(1, 1000, 500), meter.snapshot())
    }

    @Test
    fun whatWasThereBeforeCountsOnlyAsLoaded() {
        val song = meter.begin(present = 1_000_000)
        time += 1000
        song.add(500)
        assertEquals(Snapshot(1, 1_000_500, 500), meter.snapshot())
    }
}
