package io.github.jeansy91.fjolka.offline

import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.downloads.DownloadStore
import io.github.jeansy91.fjolka.offline.Catalog.Companion.array
import io.github.jeansy91.fjolka.offline.Catalog.Companion.fold
import io.github.jeansy91.fjolka.offline.Catalog.Companion.sortKey
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.net.URLDecoder
import java.time.OffsetDateTime

/** What the app answers instead of the server. */
class Answer(val status: Int, val type: String, val headers: Map<String, String>, val body: ByteArray)

/**
 * The server's API as far as the downloads can answer it (docs/android.md,
 * "Offline"): the same addresses and JSON, everything else gets 503. Blocking.
 */
class OfflineServer(
    private val store: DownloadStore,
    private val status: StatusStore,
    /** Plays that wait to be sent: they are history too. */
    private val waiting: () -> List<JSONObject>,
    private val cover: (albumId: Long, rev: Long) -> File?,
    private val csp: () -> String?,
) {
    private var cached: Catalog? = null
    private var cachedAt = Pair(0L, -1L)

    @Synchronized
    private fun catalog(): Catalog {
        val at = store.owner to store.generation
        return cached?.takeIf { cachedAt == at } ?: Catalog(store, at.first).also {
            cached = it
            cachedAt = at
        }
    }

    fun answer(status: Int, type: String, body: ByteArray): Answer {
        val headers = mutableMapOf(
            "X-Content-Type-Options" to "nosniff",
            "X-Frame-Options" to "DENY",
            "Referrer-Policy" to "same-origin",
            // Nothing of this may be taken for the server's answer later.
            "Cache-Control" to "no-store",
        )
        csp()?.let { headers["Content-Security-Policy"] = it }
        return Answer(status, type, headers, body)
    }

    fun unavailable(): Answer = answer(503, JSON_TYPE, """{"error":"offline","code":"offline"}""".toByteArray())

    private fun json(value: JSONObject) = answer(200, JSON_TYPE, value.toString().toByteArray())

    /** `path` and `query` as they are in the request's URL. */
    fun handle(method: String, path: String, query: String?): Answer {
        if (method != "GET") return unavailable()
        return try {
            route(path.removePrefix("/api/").split('/'), params(query)) ?: unavailable()
        } catch (_: org.json.JSONException) {
            unavailable()
        } catch (_: IllegalArgumentException) {
            unavailable()
        }
    }

    /** The answer for the app itself; null if the downloads can't give one. */
    fun get(pathAndQuery: String): JSONObject? {
        if (catalog().songs.isEmpty()) return null
        val answer = handle("GET", pathAndQuery.substringBefore('?'), pathAndQuery.substringAfter('?', ""))
        return if (answer.status == 200) JSONObject(answer.body.decodeToString()) else null
    }

    /** The collection downloaded last, with the context of its plays. */
    fun newest(): Pair<List<Track>, String>? = catalog().collections.lastOrNull()?.let {
        val key = it.row.key
        it.tracks to if (key.kind == "liked") "liked" else "${key.kind}:${key.id}"
    }

    private fun params(query: String?): Map<String, String> = query.orEmpty().split('&').filter { it.isNotEmpty() }
        .associate {
            URLDecoder.decode(it.substringBefore('='), "UTF-8") to URLDecoder.decode(it.substringAfter('=', ""), "UTF-8")
        }

    private fun route(parts: List<String>, query: Map<String, String>): Answer? {
        val id = parts.getOrNull(1)?.toLongOrNull()
        val shape = parts.mapIndexed { i, part -> if (i == 1 && id != null) "{id}" else part }.joinToString("/")
        val c = catalog()
        return when (shape) {
            "auth/status" -> status.current()?.let { json(it.put("offline", true)) }
            "me" -> status.current()?.optJSONObject("user")?.let(::json)
            "stats" -> json(stats(c))
            "albums" -> {
                val albums = if (query["sort"] == "recent") c.albumsByAge else c.albumsByTitle
                json(page(albums.map { it.json }, query))
            }
            "albums/{id}" -> c.albums[id]?.let { album ->
                val more = c.albumsByTitle.filter { it.artistId == album.artistId && it.id != album.id }.take(12)
                json(
                    JSONObject(album.json.toString()).put("tracks", array(album.tracks))
                        .put("moreByArtist", JSONArray(more.map { it.json })),
                )
            }
            "albums/{id}/cover" -> picture(id!!, query["v"]?.toLongOrNull() ?: 0)
            "artists" -> json(page(c.artistIds.map(c::artist), query))
            "artists/{id}" -> id!!.let { artist -> c.artistName(artist)?.let { json(artist(c, artist)) } }
            "artists/{id}/tracks" -> c.artistName(id!!)?.let { json(items(array(c.artistTracks(id)))) }
            "playlists" -> json(playlists(c, own = true))
            "playlists/shared" -> json(playlists(c, own = false))
            "playlists/{id}" -> c.collection("playlist", id!!)?.let { json(playlist(it).put("tracks", array(it.tracks))) }
            "likes" -> json(items(array(liked(c))))
            "mixes" -> json(items(JSONArray(c.kind("mix").map(::made))))
            "mixes/{id}" -> c.collection("mix", id!!)?.let { json(made(it).put("tracks", picks(c, it))) }
            "themes" -> {
                val (mine, forYou) = c.kind("theme").partition { it.detail.optString("kind") == "custom" }
                json(
                    JSONObject().put("forYou", JSONArray(forYou.map(::made))).put("mine", JSONArray(mine.map(::made)))
                        .put("suggestions", JSONArray()),
                )
            }
            "themes/{id}" -> c.collection("theme", id!!)?.let { json(made(it).put("tracks", picks(c, it))) }
            "plays" -> json(page(history(c), query))
            "search" -> json(search(c, query))
            else -> null
        }
    }

    private fun items(array: JSONArray) = JSONObject().put("items", array)

    // The cursor is simply how many came before.
    private fun page(all: List<JSONObject>, query: Map<String, String>): JSONObject {
        val limit = (query["limit"]?.toIntOrNull() ?: 0).let { if (it <= 0) 60 else minOf(it, 500) }
        val from = (query["cursor"]?.toIntOrNull() ?: 0).coerceIn(0, all.size)
        val to = minOf(all.size, from + limit)
        val page = items(JSONArray(all.subList(from, to)))
        if (to < all.size) page.put("next", to.toString())
        return page
    }

    private fun stats(c: Catalog) = JSONObject()
        .put("artists", c.artistIds.size)
        .put("albums", c.albums.size)
        .put("tracks", c.songs.size)
        .put("durationMs", c.songs.values.sumOf { it.durationMs })
        .put("sizeBytes", store.songs(store.owner).sumOf { it.size })

    private fun artist(c: Catalog, id: Long): JSONObject {
        val tracks = c.artistTracks(id)
        val nothing = JSONObject().put("de", JSONObject.NULL).put("en", JSONObject.NULL)
        return c.artist(id)
            .put("bio", nothing)
            .put("wikipediaUrl", nothing)
            .put("nfoBio", JSONObject.NULL)
            .put("website", JSONObject.NULL)
            .put("formerNames", JSONArray())
            .put("currentName", JSONObject.NULL)
            .put("otherNames", JSONArray())
            .put("imageSource", JSONObject.NULL)
            .put("imageCreditUrl", JSONObject.NULL)
            .put("albums", JSONArray(c.albumsByTitle.filter { it.artistId == id }.map { it.json }))
            .put("trackCount", tracks.size)
            .put("durationMs", tracks.sumOf { it.durationMs })
            .put("firstYear", JSONObject.NULL)
            .put("lastYear", JSONObject.NULL)
            .put("genres", JSONArray())
            .put("topTracks", array(tracks.filter { it.artistId == id }.take(5)))
            .put("topScope", "everyone")
            .put(
                "appearsOn",
                JSONArray(
                    c.albumsByTitle.filter { a -> a.artistId != id && a.tracks.any { it.artistId == id } }.map { it.json },
                ),
            )
            .put("similar", JSONArray())
    }

    // A collection as the server describes it, counted and pictured by what is here.
    private fun summary(kept: Catalog.Kept): JSONObject {
        val json = JSONObject(kept.detail.toString())
        listOf("tracks", "import").forEach(json::remove)
        val albums = JSONArray()
        kept.tracks.filter { it.hasCover }.distinctBy { it.albumId }.take(4).forEach {
            albums.put(JSONObject().put("id", it.albumId).put("hasCover", true).put("coverRev", it.coverRev))
        }
        return json.put("albums", albums).put("durationMs", kept.tracks.sumOf { it.durationMs })
    }

    private fun made(kept: Catalog.Kept) = summary(kept).put("trackCount", kept.tracks.size)

    // No suggestions without the server.
    private fun playlist(kept: Catalog.Kept) = summary(kept).put("songCount", kept.tracks.size).put("blend", false)

    private fun playlists(c: Catalog, own: Boolean) = items(
        JSONArray(
            c.kind("playlist").filter { it.detail.optBoolean("own", true) == own }.map(::playlist)
                .sortedBy { sortKey(it.optString("name")) },
        ),
    )

    // The tracks of a mix or theme with the server's reasons.
    private fun picks(c: Catalog, kept: Catalog.Kept): JSONArray {
        val all = kept.detail.getJSONArray("tracks")
        val here = JSONArray()
        for (i in 0 until all.length()) {
            val pick = all.getJSONObject(i)
            val track = c.songs[pick.getJSONObject("track").optLong("id")] ?: continue
            here.put(JSONObject(pick.toString()).put("track", track.json))
        }
        return here
    }

    private fun liked(c: Catalog): List<Track> {
        val kept = c.collection("liked", 0)?.tracks.orEmpty()
        return (kept + c.songs.values.filter { it.liked }).distinctBy { it.id }
    }

    private fun history(c: Catalog): List<JSONObject> {
        val stored = store.history(store.owner)?.optJSONArray("items")
        val plays = waiting().asReversed() +
            (0 until (stored?.length() ?: 0)).mapNotNull { stored!!.optJSONObject(it) }
        return plays.mapNotNull { play ->
            val id = play.optLong("trackId", play.optJSONObject("track")?.optLong("id") ?: 0)
            val track = c.songs[id] ?: return@mapNotNull null
            val at = play.optString("startedAt")
            JSONObject()
                .put("track", track.json)
                .put("startedAt", at)
                .put("skipped", play.optBoolean("skipped"))
                .put("context", play.optString("context"))
        }
            .distinctBy { it.getJSONObject("track").getLong("id") to instant(it.getString("startedAt")) }
            .sortedByDescending { instant(it.getString("startedAt")) }
    }

    private fun instant(text: String) = try {
        OffsetDateTime.parse(text).toInstant().toEpochMilli()
    } catch (_: java.time.format.DateTimeParseException) {
        0L
    }

    private fun search(c: Catalog, query: Map<String, String>): JSONObject {
        val q = fold(query["q"].orEmpty().take(200))
        val words = q.split(' ').filter { it.isNotEmpty() }.take(8)
        val kind = query["type"].orEmpty()
        val limit = (query["limit"]?.toIntOrNull() ?: 0).let { if (it <= 0) 10 else minOf(it, 500) }
        val offset = if (kind.isEmpty()) 0 else (query["offset"]?.toIntOrNull() ?: 0).coerceAtLeast(0)

        // Every word somewhere; what starts with the request first.
        fun <T> find(all: Collection<T>, name: (T) -> String, more: (T) -> String): List<T> {
            if (words.isEmpty()) return emptyList()
            return all.map { it to fold(name(it)) }
                .filter { (item, title) -> "$title ${fold(more(item))}".let { text -> words.all { it in text } } }
                .sortedWith(
                    compareByDescending<Pair<T, String>> { it.second.startsWith(q) }
                        .thenByDescending { pair -> words.all { it in pair.second } }
                        .thenBy { it.second },
                )
                .map { it.first }
        }
        val result = JSONObject()
        fun put(key: String, found: () -> List<JSONObject>) {
            if (kind.isNotEmpty() && kind != key) {
                result.put(key, JSONArray())
                return
            }
            val all = found()
            result.put(key, JSONArray(all.drop(offset).take(limit)))
            if (kind == key) result.put("total", all.size)
        }
        put("artists") { find(c.artistIds, { c.artistName(it).orEmpty() }, { "" }).map(c::artist) }
        put("albums") { find(c.albums.values, { it.title }, { it.artist }).map { it.json } }
        put("tracks") { find(c.songs.values, { it.title }, { "${it.artist} ${it.albumTitle}" }).map { it.json } }
        return result
    }

    private fun picture(albumId: Long, rev: Long): Answer? {
        val file = cover(albumId, rev) ?: return null
        val bytes = try {
            file.readBytes()
        } catch (_: java.io.IOException) {
            return null
        }
        val type = when {
            bytes.size > 2 && bytes[0] == 0xFF.toByte() && bytes[1] == 0xD8.toByte() -> "image/jpeg"
            bytes.size > 4 && bytes[0] == 0x89.toByte() && bytes[1] == 'P'.code.toByte() -> "image/png"
            else -> "image/webp"
        }
        return answer(200, type, bytes)
    }

    private companion object {
        const val JSON_TYPE = "application/json; charset=utf-8"
    }
}
