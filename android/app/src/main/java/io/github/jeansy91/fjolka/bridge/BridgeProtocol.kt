package io.github.jeansy91.fjolka.bridge

import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.player.Radio
import org.json.JSONArray
import org.json.JSONObject

/** A play report so far and where to start, as sent with `queue` and `jump`. */
data class Start(val positionMs: Long, val play: Boolean, val startedAt: String, val listenedMs: Long)

data class Settings(val quality: String, val transcode: Boolean, val range: Int)

/** The messages of the page (docs/android.md). */
sealed interface PageMessage {
    /** Those that change what plays; they are numbered. */
    sealed interface Command : PageMessage {
        val seq: Long
    }

    data class Hello(val userId: Long, val settings: Settings) : PageMessage
    data class Changed(val settings: Settings) : PageMessage
    data class Queue(
        override val seq: Long,
        val tracks: List<Track>,
        val keys: List<Long>,
        val index: Int,
        val context: String,
        val radio: Radio?,
        val start: Start?,
        /** While shuffled: the keys in the order to go back to. */
        val original: List<Long>? = null,
    ) : Command
    data class Jump(override val seq: Long, val key: Long, val start: Start) : Command
    data class Play(override val seq: Long) : Command
    data class Pause(override val seq: Long) : Command
    data class Seek(override val seq: Long, val positionMs: Long) : Command
    data class Stop(override val seq: Long, val forget: Boolean) : Command
    data class Volume(val volume: Float) : PageMessage
    data class Car(val autoplay: Boolean) : PageMessage
    data class App(val autoUpdate: Boolean) : PageMessage
    data class Update(val action: Action) : PageMessage {
        enum class Action { ALLOW, CHECK, INSTALL }
    }
    data object Sync : PageMessage
    /** The page has liked or disliked a song, or taken that back. */
    data class Rated(val id: Long, val liked: Boolean, val disliked: Boolean) : PageMessage
    data class Theme(val background: String, val dark: Boolean) : PageMessage

    companion object {
        private const val MAX_LENGTH = 8_000_000
        private const val MAX_QUEUE = 2000
        private val qualities = setOf("original", "max", "high", "normal", "low")

        /** Null for anything that isn't a well-formed message: it is ignored. */
        fun parse(text: String?): PageMessage? {
            if (text == null || text.length > MAX_LENGTH) return null
            return try {
                read(JSONObject(text))
            } catch (_: Exception) {
                null
            } catch (_: StackOverflowError) {
                // Absurdly deep nesting.
                null
            }
        }

        private fun read(json: JSONObject): PageMessage? {
            fun seq() = json.getLong("seq").also { require(it > 0) }
            return when (json.optString("type")) {
                "hello" -> Hello(json.getLong("userId"), settings(json)).takeIf { it.userId > 0 }
                "settings" -> Changed(settings(json))
                "queue" -> queue(json, seq())
                "jump" -> Jump(seq(), json.getLong("key"), start(json))
                "play" -> Play(seq())
                "pause" -> Pause(seq())
                "seek" -> Seek(seq(), millis(json.getDouble("position")))
                "stop" -> Stop(seq(), json.optBoolean("forget"))
                "volume" -> {
                    val volume = json.getDouble("volume")
                    if (volume.isFinite()) Volume(volume.toFloat().coerceIn(0f, 1f)) else null
                }
                "car" -> Car(json.getBoolean("autoplay"))
                "app" -> App(json.getBoolean("autoUpdate"))
                "update" -> Update.Action.entries.firstOrNull { it.name.lowercase() == json.getString("action") }?.let(::Update)
                "sync" -> Sync
                "rated" -> Rated(json.getLong("id"), json.getBoolean("liked"), json.getBoolean("disliked"))
                    .takeIf { it.id > 0 && !(it.liked && it.disliked) }
                "theme" -> {
                    val color = json.getString("background")
                    if (Regex("#[0-9a-fA-F]{6}").matches(color)) Theme(color, json.getBoolean("dark")) else null
                }
                else -> null
            }
        }

        private fun settings(json: JSONObject) = Settings(
            json.optString("quality").takeIf { it in qualities } ?: "original",
            json.optBoolean("transcode"),
            json.optInt("range", 1).coerceIn(0, 100),
        )

        private fun millis(seconds: Double): Long {
            require(seconds.isFinite())
            return (seconds.coerceIn(0.0, 1e7) * 1000).toLong()
        }

        private fun start(json: JSONObject) = Start(
            millis(json.getDouble("position")),
            json.getBoolean("play"),
            json.optString("startedAt").take(40),
            json.optLong("listenedMs").coerceAtLeast(0),
        )

        // Unless it names every entry there is no order to go back to.
        private fun original(array: JSONArray?, keys: List<Long>): List<Long>? {
            if (array == null || array.length() > MAX_QUEUE * 2) return null
            val known = keys.toHashSet()
            val order = List(array.length()) { array.optLong(it) }.filter { it in known }.distinct()
            return order.takeIf { it.size == keys.size }
        }

        private fun queue(json: JSONObject, seq: Long): Queue? {
            val tracks = json.getJSONArray("tracks")
            val keys = json.getJSONArray("keys")
            val size = tracks.length()
            if (size == 0 || size > MAX_QUEUE || keys.length() != size) return null
            val ids = List(size) { keys.getLong(it) }
            if (ids.any { it <= 0 } || ids.toSet().size != size) return null
            val songs = List(size) { Track.from(tracks.getJSONObject(it)) ?: return null }
            val index = json.getInt("index")
            if (index !in 0 until size) return null
            return Queue(
                seq, songs, ids, index,
                json.optString("context").take(200),
                Radio.from(json.optJSONObject("radio")),
                if (json.has("position")) start(json) else null,
                original(json.optJSONArray("original"), ids),
            )
        }
    }
}
