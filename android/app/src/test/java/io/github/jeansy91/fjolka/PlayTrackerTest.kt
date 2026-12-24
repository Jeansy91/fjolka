package io.github.jeansy91.fjolka

import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.player.Entry
import io.github.jeansy91.fjolka.player.PlayTracker
import io.github.jeansy91.fjolka.player.StreamSource
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner

@RunWith(RobolectricTestRunner::class)
class PlayTrackerTest {
    private var time = 0L
    private val play = PlayTracker({ time })
    private fun track(format: String = "mp3") = Track.from(Harness.track(5, format, durationMs = 10_000))!!
    private fun entry() = Entry(1, track(), "u", false)

    @Test
    fun onlyPlayingTimeCounts() {
        play.start(entry(), "album:3")
        play.count(true)
        time += 3000
        play.count(false) // paused or buffering
        time += 60_000
        play.count(true)
        time += 2000
        play.count(true)
        val report = play.report(movedOn = true)!!
        assertEquals(5000, report.getLong("playedMs"))
        assertTrue(report.getBoolean("skipped"))
        assertEquals("album:3", report.getString("context"))
    }

    @Test
    fun skippedMeansLeftBeforeNinetyPercent() {
        play.start(entry(), "", listenedMs = 9000)
        assertFalse(play.report(movedOn = true)!!.getBoolean("skipped"))
        play.start(entry(), "", listenedMs = 2000)
        assertFalse(play.report(movedOn = false)!!.getBoolean("skipped"))
    }

    @Test
    fun underASecondIsNoPlayAndAKeptPlayKeepsItsStart() {
        play.start(entry(), "", listenedMs = 999)
        assertNull(play.report(movedOn = true))
        play.start(entry(), "", "2026-12-24T10:00:00.000Z", 2000)
        assertEquals("2026-12-24T10:00:00.000Z", play.report(movedOn = false, keep = true)!!.getString("startedAt"))
        assertEquals(2000, play.listenedMs)
    }

    @Test
    fun streamChoice() {
        val base = "http://s/api/tracks/5/stream"
        fun url(format: String, quality: String, ffmpeg: Boolean = true, force: Boolean = false, start: Long = 0) =
            StreamSource.of("http://s", track(format), quality, ffmpeg, force, start).url
        for (format in listOf("mp3", "flac", "m4a", "mp4", "aac", "ogg", "oga", "opus", "wav")) {
            assertEquals(base, url(format, "original"))
        }
        assertEquals("$base?format=opus&bitrate=320", url("wma", "original"))
        assertEquals("$base?format=opus&bitrate=320", url("mp3", "original", force = true))
        assertEquals("$base?format=opus&bitrate=320", url("mp3", "max"))
        assertEquals("$base?format=opus&bitrate=192", url("mp3", "high"))
        assertEquals("$base?format=opus&bitrate=128", url("mp3", "normal"))
        assertEquals("$base?format=opus&bitrate=64&start=12.3", url("mp3", "low", start = 12_300))
        assertEquals(base, url("wma", "low", ffmpeg = false, start = 5000))
    }
}
