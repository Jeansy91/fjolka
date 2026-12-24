package io.github.jeansy91.fjolka.offline

import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.downloads.CollectionKey
import io.github.jeansy91.fjolka.downloads.CollectionRow
import io.github.jeansy91.fjolka.downloads.DownloadStore
import io.github.jeansy91.fjolka.downloads.SongRow
import org.json.JSONArray
import org.json.JSONObject
import java.text.Normalizer
import java.util.Locale

/**
 * What is on the phone, arranged the way the server's API tells it: only songs
 * with a file, and only collections that have one. Built from the store.
 */
class Catalog(store: DownloadStore, private val owner: Long) {
    /** In the order they were wanted. */
    val songs: Map<Long, Track> = store.songs(owner).filter { it.file != null }
        .mapNotNull { SongRow.track(it.json) }.associateBy { it.id }

    class Kept(val row: CollectionRow, val tracks: List<Track>, val detail: JSONObject)

    val collections: List<Kept> = store.links(owner).let { links ->
        store.collections(owner).mapNotNull { row ->
            val tracks = links[row.key].orEmpty().mapNotNull(songs::get)
            val detail = if (tracks.isEmpty()) null else store.detail(owner, row.key)
            detail?.let { Kept(row, tracks, it) }
        }
    }

    fun collection(kind: String, id: Long): Kept? = collections.firstOrNull { it.row.key == CollectionKey(kind, id) }

    fun kind(kind: String): List<Kept> = collections.filter { it.row.key.kind == kind }

    class Album(val id: Long, val artistId: Long, val artist: String, val title: String, val tracks: List<Track>, val json: JSONObject)

    val albums: Map<Long, Album> = songs.values.groupBy { it.albumId }.mapValues { (id, unsorted) ->
        val tracks = unsorted.sortedWith(
            compareBy<Track> { it.json.optInt("discNo", 0) }
                .thenBy { it.json.optInt("trackNo", Int.MAX_VALUE) }
                .thenBy { it.title },
        )
        val known = collections.firstOrNull { it.row.key == CollectionKey("album", id) }?.detail
        // Without the album itself, its artist is the one most of its songs are by.
        val main = tracks.groupBy { it.artistId }.values.maxBy { it.size }.first()
        val artistId = known?.optJSONObject("artist")?.optLong("id") ?: main.artistId
        val artist = known?.optJSONObject("artist")?.optString("name") ?: main.artist
        val title = known?.optString("title") ?: main.albumTitle
        val cover = tracks.firstOrNull { it.hasCover }
        val json = JSONObject()
            .put("id", id)
            .put("title", title)
            .put("artist", JSONObject().put("id", artistId).put("name", artist))
            .put("year", known?.opt("year") ?: JSONObject.NULL)
            .put("genre", known?.opt("genre") ?: JSONObject.NULL)
            .put("trackCount", tracks.size)
            .put("durationMs", tracks.sumOf { it.durationMs })
            .put("lossless", tracks.all { it.json.optBoolean("lossless") })
            .put("hasCover", cover != null)
            .put("coverRev", cover?.coverRev ?: 0)
            .put("coverRetouched", false)
            .put("mbid", known?.opt("mbid") ?: JSONObject.NULL)
            .put("releaseGroupMbid", known?.opt("releaseGroupMbid") ?: JSONObject.NULL)
        Album(id, artistId, artist, title, tracks, json)
    }

    /** By title, as the server orders them. */
    val albumsByTitle: List<Album> by lazy { albums.values.sortedBy { sortKey(it.title) } }

    /** Newest download first. */
    val albumsByAge: List<Album> by lazy {
        songs.values.map { it.albumId }.reversed().distinct().mapNotNull(albums::get)
    }

    fun artistName(id: Long): String? = albums.values.firstOrNull { it.artistId == id }?.artist
        ?: songs.values.firstOrNull { it.artistId == id }?.artist

    fun artist(id: Long): JSONObject {
        val own = albums.values.filter { it.artistId == id }
        val cover = own.firstOrNull { it.json.getBoolean("hasCover") }
            ?: songs.values.firstOrNull { it.artistId == id && it.hasCover }?.let { albums[it.albumId] }
        return JSONObject()
            .put("id", id)
            .put("name", artistName(id).orEmpty())
            .put("albumCount", own.size)
            .put("coverAlbumId", cover?.id ?: JSONObject.NULL)
            .put("coverRev", cover?.json?.getLong("coverRev") ?: 0)
            .put("mbid", JSONObject.NULL)
            .put("hasImage", false)
            .put("imageRev", 0)
    }

    /** Those with an album, as the server lists them. */
    val artistIds: List<Long> by lazy {
        albums.values.map { it.artistId }.distinct().sortedBy { sortKey(artistName(it).orEmpty()) }
    }

    /** All songs by an artist and on their albums, in album order. */
    fun artistTracks(id: Long): List<Track> = albums.values
        .sortedWith(compareBy<Album> { it.json.optInt("year", Int.MAX_VALUE) }.thenBy { sortKey(it.title) })
        .flatMap { album -> album.tracks.filter { it.artistId == id || album.artistId == id } }

    companion object {
        private val MARKS = Regex("\\p{Mn}+")
        private val SPACE = Regex("\\s+")

        /** Lower case without accents, like the server's search. */
        fun fold(text: String): String {
            var s = text.lowercase(Locale.ROOT)
            for ((from, to) in listOf("ß" to "ss", "æ" to "ae", "ø" to "o", "œ" to "oe", "ł" to "l", "đ" to "d", "þ" to "th")) {
                s = s.replace(from, to)
            }
            return Normalizer.normalize(s, Normalizer.Form.NFD).replace(MARKS, "").trim().replace(SPACE, " ")
        }

        fun sortKey(name: String): String {
            val key = fold(name)
            for (article in listOf("the ", "die ", "der ", "das ")) {
                if (key.startsWith(article) && key.length > article.length) return key.substring(article.length)
            }
            return key
        }

        fun array(tracks: List<Track>) = JSONArray(tracks.map { it.json })
    }
}
