package io.github.jeansy91.fjolka.data

import org.json.JSONObject

/**
 * A song as the server's API describes it. The JSON is kept whole: it goes back
 * to the page unchanged, including fields the app doesn't know.
 */
class Track private constructor(val json: JSONObject) {
    val id: Long = json.getLong("id")
    val title: String = json.getString("title")
    val artist: String = json.getJSONObject("artist").optString("name")
    val artistId: Long = json.getJSONObject("artist").optLong("id")
    /** The single artists of a joint credit; empty for ordinary artists. */
    val creditIds: List<Long> = json.optJSONArray("creditIds")
        ?.let { ids -> List(ids.length()) { ids.optLong(it) }.filter { it != 0L } }.orEmpty()
    /** The artists of the song: its credit first, then the single artists of a joint one. */
    val persons: List<Long> = if (creditIds.isEmpty()) listOf(artistId) else (listOf(artistId) + creditIds).distinct()
    val albumTitle: String = json.getJSONObject("album").optString("name")
    val albumId: Long = json.getJSONObject("album").optLong("id")
    val durationMs: Long = json.optLong("durationMs")
    val format: String = json.optString("format").lowercase()
    /** Older servers don't say. */
    val lossless: Boolean = json.optBoolean("lossless")
    val hasCover: Boolean = json.optBoolean("hasCover")
    val coverRev: Long = json.optLong("coverRev")
    val liked: Boolean = json.optBoolean("liked")
    val disliked: Boolean = json.optBoolean("disliked")

    fun withRating(liked: Boolean, disliked: Boolean): Track =
        Track(JSONObject(json.toString()).put("liked", liked).put("disliked", disliked))

    companion object {
        /** Null unless it has what the page and the player need. */
        fun from(json: JSONObject?): Track? {
            if (json == null) return null
            val ok = json.optLong("id") > 0 && json.opt("title") is String &&
                json.opt("artist") is JSONObject && json.opt("album") is JSONObject &&
                json.opt("durationMs") is Number
            return if (ok) Track(json) else null
        }
    }
}
