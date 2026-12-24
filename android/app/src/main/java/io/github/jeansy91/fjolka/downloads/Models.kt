package io.github.jeansy91.fjolka.downloads

import io.github.jeansy91.fjolka.data.Track
import org.json.JSONObject

/** A collection the listener keeps: an album, a playlist, the liked songs (id 0), a mix or a theme. */
data class CollectionKey(val kind: String, val id: Long)

data class CollectionRow(
    val key: CollectionKey,
    val title: String,
    val subtitle: String,
    /** `[{id, hasCover, coverRev}]` for the cover. */
    val albums: String,
    /** Compared with the server at least once. */
    val synced: Boolean,
    /** No longer on the server. */
    val gone: Boolean,
)

data class SongRow(
    val track: Long,
    val json: String,
    /** The file's name; null while there is none. */
    val file: String?,
    val size: Long,
    val state: Int,
    val fails: Int,
    /** How often a file of it didn't play. */
    val broken: Int,
    val signature: String,
) {
    companion object {
        const val WANTED = 0
        const val DONE = 1
        const val FAILED = 2
        const val TRIES = 3

        /** Changes when the library replaced the song's file. */
        fun signature(track: Track): String =
            "${track.format}|${track.json.optString("bitrate")}|${track.durationMs}"

        fun track(json: String): Track? = try {
            Track.from(JSONObject(json))
        } catch (_: org.json.JSONException) {
            null
        }
    }
}
