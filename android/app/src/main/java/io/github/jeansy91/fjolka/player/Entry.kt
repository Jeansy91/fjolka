package io.github.jeansy91.fjolka.player

import io.github.jeansy91.fjolka.data.Track
import org.json.JSONObject

/** The radio that feeds a queue. */
data class Radio(val kind: String, val id: Long, val label: String) {
    fun json(): JSONObject = JSONObject().put("kind", kind).put("id", id).put("label", label)

    companion object {
        fun from(json: JSONObject?): Radio? {
            val kind = json?.optString("kind")
            if (kind != "track" && kind != "artist") return null
            val id = json.optLong("id")
            return if (id > 0) Radio(kind, id, json.optString("label")) else null
        }
    }
}

/** Where a new queue comes from; reported with its plays. */
data class QueueSource(
    val context: String,
    val radio: Radio? = null,
    /** For a shuffled list: the places its songs have, in the order to go back to. */
    val original: List<Int>? = null,
)

/**
 * One queue entry and the stream that is loaded for it. It travels as the tag
 * of its MediaItem, which stays within this process.
 */
data class Entry(
    /** Identifies the entry: a song can be queued twice. 0 while not queued yet. */
    val key: Long,
    val track: Track,
    val url: String,
    val transcoded: Boolean,
    /** A transcode was asked for because the original failed. */
    val forced: Boolean = false,
    /** Where in the song the stream starts (seeking in a live transcode). */
    val offsetMs: Long = 0,
    /** Set on items of a queue that isn't playing yet. */
    val source: QueueSource? = null,
    /** The stream is the downloaded file. */
    val local: Boolean = false,
    /** Names the stream in the song cache. */
    val cacheKey: String? = null,
) {
    /** What plays is the song without loss. */
    val lossless: Boolean
        // A download in another quality is an Opus file, and not marked as transcoded.
        get() = track.lossless && !transcoded && !(local && url.endsWith(".opus"))
}
