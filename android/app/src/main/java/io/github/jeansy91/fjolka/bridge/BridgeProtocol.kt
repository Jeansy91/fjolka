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
    data class Update(val action: Action) : PageMessage {
        enum class Action { ALLOW, CHECK, INSTALL }
    }
    data object Sync : PageMessage
    /** The page has liked or disliked a song, or taken that back. */
    data class Rated(val id: Long, val liked: Boolean, val disliked: Boolean) : PageMessage

    /** Keep a collection on the phone, or delete it. */
    data class Download(val kind: String, val id: Long, val on: Boolean) : PageMessage
    data class DownloadsAction(val action: Action) : PageMessage {
        enum class Action(val wire: String) {
            REFRESH("refresh"), RETRY("retry"), CLEAR("clear"), CLEAR_OTHERS("clearOthers")
        }
    }
    data class DownloadSettings(val quality: String?, val wifiOnly: Boolean?, val offline: Boolean?) : PageMessage
    /** A play report the page couldn't send, with the fields the server knows. */
    data class Report(val body: JSONObject) : PageMessage
    data object Check : PageMessage
    /** Look for Chromecasts on the phone's network, see CastSearch. */
    data object CastSearch : PageMessage
    /** Open the system's output switcher, see OutputPicker. */
    data object OutputPicker : PageMessage
    /** Settings of the song cache; only what is given changes. */
    data class Cache(val limit: Long?, val mobile: Boolean?, val playlists: Boolean?, val clear: Boolean) : PageMessage
    /** `name`: the colour theme; null from an older server or if unknown. */
    data class Theme(val background: String, val dark: Boolean, val name: String?) : PageMessage

    companion object {
        private const val MAX_LENGTH = 8_000_000
        private const val MAX_QUEUE = 2000
        private const val MAX_REPORT = 2000
        private const val MAX_CACHE = 1e12
        private val qualities = setOf("original", "max", "high", "normal", "low")
        private val kinds = setOf("album", "playlist", "liked", "mix", "theme")
        private val themes = setOf("nordlicht", "glut", "fjord")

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
                "update" -> Update.Action.entries.firstOrNull { it.name.lowercase() == json.getString("action") }?.let(::Update)
                "sync" -> Sync
                "rated" -> Rated(json.getLong("id"), json.getBoolean("liked"), json.getBoolean("disliked"))
                    .takeIf { it.id > 0 && !(it.liked && it.disliked) }
                "download" -> download(json)
                "downloads" -> DownloadsAction.Action.entries.firstOrNull { it.wire == json.getString("action") }
                    ?.let(::DownloadsAction)
                "downloadSettings" -> DownloadSettings(
                    json.optString("quality").takeIf { it in qualities },
                    json.opt("wifiOnly") as? Boolean,
                    json.opt("offline") as? Boolean,
                )
                "report" -> report(json.getJSONObject("body"))
                "check" -> Check
                "castSearch" -> CastSearch
                "outputPicker" -> OutputPicker
                "cache" -> Cache(
                    (json.opt("limit") as? Number)?.toDouble()?.coerceIn(0.0, MAX_CACHE)?.toLong(),
                    json.opt("mobile") as? Boolean,
                    json.opt("playlists") as? Boolean,
                    json.optString("action") == "clear",
                )
                "theme" -> {
                    val color = json.getString("background")
                    val name = (json.opt("name") as? String)?.takeIf { it in themes }
                    if (Regex("#[0-9a-fA-F]{6}").matches(color)) Theme(color, json.getBoolean("dark"), name) else null
                }
                else -> null
            }
        }

        private fun settings(json: JSONObject) = Settings(
            json.optString("quality").takeIf { it in qualities } ?: "original",
            json.optBoolean("transcode"),
            json.optInt("range", 1).coerceIn(0, 100),
        )

        private fun download(json: JSONObject): Download? {
            val kind = json.getString("kind")
            if (kind !in kinds) return null
            val id = json.getLong("id")
            if (if (kind == "liked") id != 0L else id <= 0) return null
            return Download(kind, id, json.getBoolean("on"))
        }

        // The body of POST /api/plays, rebuilt so that nothing else travels with it.
        private fun report(body: JSONObject): Report? {
            if (body.toString().length > MAX_REPORT) return null
            fun number(name: String): Long? = (body.opt(name) as? Number)?.toLong()?.takeIf { it >= 0 }
            val track = number("trackId")?.takeIf { it > 0 } ?: return null
            val startedAt = body.opt("startedAt") as? String ?: return null
            java.time.OffsetDateTime.parse(startedAt)
            val context = body.optString("context")
            if (context.length > 200) return null
            return Report(
                JSONObject()
                    .put("trackId", track)
                    .put("startedAt", startedAt)
                    .put("playedMs", number("playedMs") ?: return null)
                    .put("durationMs", number("durationMs") ?: return null)
                    .put("skipped", body.opt("skipped") as? Boolean ?: false)
                    .put("context", context),
            )
        }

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
