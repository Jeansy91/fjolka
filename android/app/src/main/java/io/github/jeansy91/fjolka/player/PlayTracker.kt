package io.github.jeansy91.fjolka.player

import io.github.jeansy91.fjolka.data.Track
import org.json.JSONObject
import java.time.Instant
import java.time.temporal.ChronoUnit

/**
 * The play of the current song: when it started and how long it was heard.
 * Time is counted only while the player really plays, so seeking and
 * buffering don't count. The rules are those of the web app.
 */
class PlayTracker(private val clock: () -> Long, private val now: () -> Instant = Instant::now) {
    var key: Long? = null
        private set
    var startedAt: String = timestamp()
        private set
    private var listened = 0L
    private var track: Track? = null
    private var since: Long? = null
    var context = ""

    val listenedMs: Long get() = listened + (since?.let { clock() - it } ?: 0)

    /** Count the time up to now; `playing` says whether it goes on counting. */
    fun count(playing: Boolean) {
        val at = clock()
        since?.let { listened += at - it }
        since = if (playing && track != null) at else null
    }

    fun start(entry: Entry?, context: String, startedAt: String? = null, listenedMs: Long = 0) {
        key = entry?.key
        track = entry?.track
        this.context = context
        this.startedAt = startedAt?.takeIf { it.isNotEmpty() } ?: timestamp()
        listened = listenedMs
        since = null
    }

    /** The song is still the same one, but its data changed (likes). */
    fun update(entry: Entry) {
        if (entry.key == key) track = entry.track
    }

    /**
     * The report of this play, or null if too little was heard. `movedOn`
     * means the listener left the song before its end, which counts as a skip.
     * With `keep` the play may go on and is reported again later; the server
     * merges the two by `startedAt`.
     */
    fun report(movedOn: Boolean, keep: Boolean = false): JSONObject? {
        val song = track ?: return null
        val played = listenedMs
        val at = startedAt
        if (!keep) {
            listened = 0
            since = since?.let { clock() }
            if (played > 0) startedAt = timestamp()
        }
        if (played < MIN_REPORT_MS) return null
        return JSONObject()
            .put("trackId", song.id)
            .put("startedAt", at)
            .put("playedMs", played)
            .put("durationMs", song.durationMs)
            .put("skipped", movedOn && played < song.durationMs * 0.9)
            .put("context", context)
    }

    private fun timestamp(): String = now().truncatedTo(ChronoUnit.MILLIS).toString()

    private companion object {
        const val MIN_REPORT_MS = 1000
    }
}
