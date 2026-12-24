@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka.service

import android.content.Context
import android.net.Uri
import android.os.Bundle
import androidx.core.net.toUri
import androidx.media3.common.MediaItem
import androidx.media3.common.MediaMetadata
import androidx.media3.session.MediaConstants
import io.github.jeansy91.fjolka.R
import io.github.jeansy91.fjolka.covers.CoverProvider
import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.net.Api
import io.github.jeansy91.fjolka.net.ApiException
import io.github.jeansy91.fjolka.player.MediaItems
import io.github.jeansy91.fjolka.player.QueueSource
import io.github.jeansy91.fjolka.player.Radio
import io.github.jeansy91.fjolka.player.Shuffle
import org.json.JSONArray
import org.json.JSONObject
import java.io.IOException
import java.util.Locale
import java.util.concurrent.Callable
import java.util.concurrent.ExecutionException
import java.util.concurrent.Executors
import java.util.concurrent.Future

/** A queue to play: what a tapped row or a spoken request stands for. */
data class Selection(val tracks: List<Track>, val index: Int, val source: QueueSource)

/**
 * The browse tree for Android Auto and other media browsers. It is used while
 * driving: few taps, little to read. IDs: `mix/{id}`, `theme/{id}`,
 * `radio/{artist|track}/{id}`, `artist/{id}` and `…/play` play at once;
 * `playlist/{id}`, `album/{id}` and `liked` open and hold `…/play`, `…/shuffle`
 * and `…/track/{trackId}/{position}`. Contexts are those of the web app.
 * Blocking: not for the main thread.
 */
class BrowseTree(private val context: Context, private val api: Api, private val range: () -> Int) {
    fun root(): MediaItem = folder(ROOT, context.getString(R.string.app_name))

    fun tabs(): List<MediaItem> = listOf(
        tab(HOME, R.string.tab_home, R.drawable.ic_tab_home, playable = GRID, browsable = GRID),
        tab(PLAYLISTS, R.string.tab_playlists, R.drawable.ic_tab_playlists, playable = LIST, browsable = GRID),
        tab(RADIOS, R.string.tab_radios, R.drawable.ic_tab_radios, playable = GRID, browsable = LIST),
        tab(ALBUMS, R.string.tab_albums, R.drawable.ic_tab_albums, playable = LIST, browsable = GRID),
    )

    fun children(id: String): List<MediaItem> = when {
        id == ROOT -> tabs()
        id == HOME -> home()
        id == PLAYLISTS -> playlists()
        id == RADIOS -> radios()
        id == ALBUMS -> objects(api.get("/api/albums?sort=recent&limit=100").optJSONArray("items")).map(::album)
        else -> {
            val list = list(id) ?: throw ApiException(404)
            // Hosts cut long lists anyway; playing one still plays all of it.
            val rows = list.first.take(MAX_SONGS).mapIndexed { i, track ->
                MediaItem.Builder()
                    .setMediaId("$id/track/${track.id}/$i")
                    .setMediaMetadata(MediaItems.metadata(track).build())
                    .build()
            }
            if (rows.isEmpty()) {
                rows
            } else {
                listOf(
                    row("$id/play", context.getString(R.string.play), null, drawable(R.drawable.ic_play)),
                    row("$id/shuffle", context.getString(R.string.shuffle), null, drawable(R.drawable.ic_shuffle)),
                ) + rows
            }
        }
    }

    /** What playing an ID means; null if it means nothing (any more). */
    fun select(id: String): Selection? {
        val parts = id.split('/')
        val number = parts.getOrNull(1)?.toLongOrNull()
        return when {
            parts.size == 2 && parts[0] == "mix" && number != null ->
                selection(Api.tracksOf(api.get("/api/mixes/$number").optJSONArray("tracks"), "track"), "mix:$number")
            parts.size == 2 && parts[0] == "theme" && number != null ->
                selection(Api.tracksOf(api.get("/api/themes/$number?lang=$lang").optJSONArray("tracks"), "track"), "theme:$number")
            parts.size == 2 && parts[0] == "artist" && number != null -> artist(number)
            parts.size == 3 && parts[0] == "radio" && (parts[1] == "artist" || parts[1] == "track") -> {
                val seed = parts[2].toLongOrNull() ?: return null
                val batch = api.radio(parts[1], seed, range())
                selection(batch.tracks, batch.context)?.copy(source = QueueSource(batch.context, Radio(parts[1], seed, batch.label)))
            }
            // A search result: the found songs, from that one.
            parts.size == 4 && parts[0] == "search" -> {
                val tracks = search(Uri.decode(parts[1])).let { Api.tracksOf(it.optJSONArray("tracks")) }
                at(tracks, parts[2], parts[3], "search")
            }
            parts.last() == "play" -> list(id.removeSuffix("/play"))?.let { (tracks, context) -> selection(tracks, context) }
            parts.last() == "shuffle" -> list(id.removeSuffix("/shuffle"))?.let { (tracks, context) ->
                val mixed = Shuffle.of(tracks.indices.toList()) { tracks[it] }
                // The places in the mixed list, in the list's own order: the way back.
                val original = IntArray(mixed.size).also { at -> mixed.forEachIndexed { i, from -> at[from] = i } }
                selection(mixed.map(tracks::get), context)?.copy(source = QueueSource(context, original = original.toList()))
            }
            parts.size >= 4 && parts[parts.size - 3] == "track" -> {
                val list = list(parts.dropLast(3).joinToString("/")) ?: return null
                at(list.first, parts[parts.size - 2], parts.last(), list.second)
            }
            else -> null
        }
    }

    private fun at(tracks: List<Track>, track: String, position: String, context: String): Selection? {
        val id = track.toLongOrNull() ?: return null
        var index = position.toIntOrNull() ?: return null
        // The list may have changed since it was shown.
        if (tracks.getOrNull(index)?.id != id) index = tracks.indexOfFirst { it.id == id }
        return if (index < 0) null else Selection(tracks, index, QueueSource(context))
    }

    private fun selection(tracks: List<Track>, context: String): Selection? =
        if (tracks.isEmpty()) null else Selection(tracks, 0, QueueSource(context))

    private fun artist(id: Long) =
        selection(Api.tracksOf(api.get("/api/artists/$id/tracks").optJSONArray("items")), "artist:$id")

    // The songs of a list that can be opened, with the context of its plays.
    private fun list(id: String): Pair<List<Track>, String>? {
        if (id == LIKED) return liked() to "liked"
        val parts = id.split('/')
        val number = parts.getOrNull(1)?.toLongOrNull()?.takeIf { parts.size == 2 } ?: return null
        return when (parts[0]) {
            "playlist" -> Api.tracksOf(api.get("/api/playlists/$number").optJSONArray("tracks")) to "playlist:$number"
            "album" -> Api.tracksOf(api.get("/api/albums/$number").optJSONArray("tracks")) to "album:$number"
            else -> null
        }
    }

    private fun liked(): List<Track> {
        val all = mutableListOf<Track>()
        var cursor = ""
        do {
            val page = api.get("/api/likes?limit=200" + if (cursor.isEmpty()) "" else "&cursor=${Api.encode(cursor)}")
            all += Api.tracksOf(page.optJSONArray("items"))
            cursor = page.optString("next")
        } while (cursor.isNotEmpty() && all.size < MAX_LIKED)
        return all
    }

    // The start page: what was heard lately, then what was made for the person.
    private fun home(): List<MediaItem> {
        // Side by side: the car waits for all of them.
        val history = load { objects(api.get("/api/plays?limit=$HISTORY").optJSONArray("items")) }
        val mixList = load { objects(api.get("/api/mixes").optJSONArray("items")) }
        val themeList = load { api.get("/api/themes?lang=$lang") }
        val plays = history.value().orEmpty()
        val mixes = mixList.value().orEmpty().map(::mix)
        val themes = themeList.value()
        fun group(key: String) = objects(themes?.optJSONArray(key)).map(::theme)
        val forYou = group("forYou")
        val mine = group("mine")
        val made = (mixes + forYou + mine).associateBy { it.mediaId }
        fun List<MediaItem>.titled(title: Int) = map { it.grouped(context.getString(title)) }
        val recent = recent(plays, made)
        // Nothing twice on one page.
        val shown = recent.mapTo(HashSet()) { it.mediaId }
        fun List<MediaItem>.below(title: Int) = filterNot { it.mediaId in shown }.titled(title)
        return recent.titled(R.string.recently_played) + mixes.below(R.string.your_mixes) +
            forYou.below(R.string.themes_for_you) + mine.below(R.string.themes_mine)
    }

    private fun mix(mix: JSONObject): MediaItem {
        val title = if (mix.optString("kind") == "discovery") {
            context.getString(R.string.discovery_mix)
        } else {
            context.getString(R.string.daily_mix, mix.optInt("position") + 1)
        }
        val artists = objects(mix.optJSONArray("artists")).joinToString(", ") { it.optString("name") }
        return row("mix/${mix.optLong("id")}", title, artists, collage(mix))
    }

    private fun theme(theme: JSONObject): MediaItem =
        row("theme/${theme.optLong("id")}", theme.optString("name"), null, collage(theme))

    /**
     * The last things played, newest first, from the history. A play that
     * doesn't say what it was started from (an older server doesn't either)
     * stands for its album. What is gone is left out.
     */
    private fun recent(plays: List<JSONObject>, made: Map<String, MediaItem>): List<MediaItem> {
        val heard = plays.mapNotNull { play ->
            val track = Track.from(play.optJSONObject("track")) ?: return@mapNotNull null
            val from = play.optString("context")
            val kind = from.substringBefore(':')
            val known = from == LIKED || kind in listOf("playlist", "album", "mix", "theme", "artist", "radio")
            (if (known) from else "album:${track.albumId}") to track
        }
        // All songs of a context: any of them may be the one that names it.
        val songs = heard.groupBy({ it.first }, { it.second })
        val playlists by lazy {
            val own = optional { objects(api.get("/api/playlists").optJSONArray("items")) }.orEmpty()
            val shared = optional { objects(api.get("/api/playlists/shared").optJSONArray("items")) }.orEmpty()
            (own + shared).associateBy { it.optLong("id") }
        }
        return songs.entries.asSequence().mapNotNull { (from, tracks) ->
            val parts = from.split(':')
            val number = parts.last().toLongOrNull() ?: 0
            when (parts[0]) {
                LIKED -> row("$LIKED/play", context.getString(R.string.liked_songs), null, drawable(R.drawable.ic_liked))
                "mix", "theme" -> made["${parts[0]}/$number"]
                "playlist" -> playlists[number]?.let { row("playlist/$number/play", it.optString("name"), null, collage(it)) }
                "album" -> tracks.firstOrNull { it.albumId == number }
                    ?.let { row("album/$number/play", it.albumTitle, it.artist, cover(it)) }
                "artist" -> tracks.firstOrNull { it.artistId == number }
                    ?.let { row("artist/$number", it.artist, null, cover(it)) }
                "radio" -> if (api.unreachable) null else radioRow(parts.getOrNull(1), number, tracks)
                else -> null
            }
        }.distinctBy { it.mediaId }.take(MAX_RECENT).toList()
    }

    private fun radioRow(kind: String?, seed: Long, tracks: List<Track>): MediaItem? {
        val radio = context.getString(R.string.radio)
        if (kind == "track") {
            val song = tracks.firstOrNull { it.id == seed } ?: return null
            return row("radio/track/$seed", song.title, radio, cover(song))
        }
        if (kind != "artist") return null
        tracks.firstOrNull { it.artistId == seed }?.let { return row("radio/artist/$seed", it.artist, radio, cover(it)) }
        // A radio of one artist that so far only played others.
        val artist = optional { api.get("/api/artists/$seed") } ?: return null
        val art = artist.optLong("coverAlbumId").takeIf { it > 0 }?.let { CoverProvider.uri(it, artist.optLong("coverRev")) }
        return row("radio/artist/$seed", artist.optString("name"), radio, art)
    }

    private fun cover(track: Track): Uri? = if (track.hasCover) CoverProvider.uri(track.albumId, track.coverRev) else null

    private fun <T : Any> load(request: () -> T): Future<T?> = loaders.submit(Callable { optional(request) })

    // Offline and signed out fail the whole page, as for every other one.
    private fun <T> Future<T>.value(): T = try {
        get()
    } catch (e: ExecutionException) {
        throw e.cause ?: e
    }

    private fun playlists(): List<MediaItem> {
        val liked = folder(LIKED, context.getString(R.string.liked_songs), art = drawable(R.drawable.ic_liked))
        val own = objects(api.get("/api/playlists").optJSONArray("items"))
        val shared = optional { objects(api.get("/api/playlists/shared").optJSONArray("items")) }.orEmpty()
        return listOf(liked) + (own + shared).map { list ->
            val own2 = list.optBoolean("own", true)
            folder("playlist/${list.optLong("id")}", list.optString("name"), if (own2) null else list.optString("owner"), collage(list))
        }
    }

    private fun radios(): List<MediaItem> {
        // A radio needs the server.
        if (api.unreachable) return emptyList()
        val stations = api.get("/api/radio/stations")
        fun group(key: String, title: Int) = objects(stations.optJSONArray(key)).mapNotNull { station ->
            val artist = station.optJSONObject("artist") ?: return@mapNotNull null
            val cover = artist.optLong("coverAlbumId").takeIf { it > 0 }?.let { CoverProvider.uri(it, artist.optLong("coverRev")) }
            row("radio/artist/${artist.optLong("id")}", artist.optString("name"), null, cover, group = context.getString(title))
        }
        return group("top", R.string.radios_top) + group("liked", R.string.radios_liked) + group("fresh", R.string.radios_fresh)
    }

    private fun album(album: JSONObject): MediaItem = folder(
        "album/${album.optLong("id")}",
        album.optString("title"),
        album.optJSONObject("artist")?.optString("name"),
        if (album.optBoolean("hasCover")) CoverProvider.uri(album.optLong("id"), album.optLong("coverRev")) else null,
        MediaMetadata.MEDIA_TYPE_ALBUM,
    )

    // Search and voice.

    private fun search(query: String): JSONObject = api.get("/api/search?q=${Api.encode(query.take(100))}&limit=25")

    fun results(query: String): List<MediaItem> {
        val found = search(query)
        val encoded = Uri.encode(query)
        val tracks = Api.tracksOf(found.optJSONArray("tracks")).mapIndexed { i, track ->
            MediaItem.Builder()
                .setMediaId("search/$encoded/${track.id}/$i")
                .setMediaMetadata(MediaItems.metadata(track).build())
                .build()
        }
        val albums = objects(found.optJSONArray("albums")).map(::album)
        val artists = objects(found.optJSONArray("artists")).map { a ->
            val cover = a.optLong("coverAlbumId").takeIf { it > 0 }?.let { CoverProvider.uri(it, a.optLong("coverRev")) }
            row("artist/${a.optLong("id")}", a.optString("name"), null, cover)
        }
        return tracks + albums + artists
    }

    /** "Play X": a playlist, artist or album of that name, else the songs found. */
    fun spoken(query: String): Selection? {
        val q = query.trim()
        fun named(items: List<JSONObject>, key: String) = items.firstOrNull { it.optString(key).equals(q, ignoreCase = true) }
        named(objects(optional { api.get("/api/playlists") }?.optJSONArray("items")), "name")?.let {
            return select("playlist/${it.optLong("id")}/shuffle")
        }
        val found = search(q)
        val artists = objects(found.optJSONArray("artists"))
        val albums = objects(found.optJSONArray("albums"))
        named(artists, "name")?.let { return artist(it.optLong("id")) }
        named(albums, "title")?.let { return album(it.optLong("id")) }
        val tracks = Api.tracksOf(found.optJSONArray("tracks"))
        if (tracks.isNotEmpty()) return selection(tracks, "search")
        albums.firstOrNull()?.let { return album(it.optLong("id")) }
        return artists.firstOrNull()?.let { artist(it.optLong("id")) }
    }

    private fun album(id: Long): Selection? = list("album/$id")?.let { selection(it.first, it.second) }

    /** What "play music" starts when nothing is queued. */
    fun discoveryMix(): Selection? {
        val mixes = objects(api.get("/api/mixes").optJSONArray("items"))
        val mix = mixes.firstOrNull { it.optString("kind") == "discovery" } ?: mixes.firstOrNull()
        if (mix != null) return select("mix/${mix.optLong("id")}")
        // Offline without a downloaded mix: what was downloaded last.
        if (!api.unreachable) return null
        val (tracks, context) = api.newestDownload() ?: return null
        return selection(Shuffle.of(tracks) { it }, context)
    }

    // Items.

    private val lang: String get() = if (Locale.getDefault().language == "de") "de" else "en"

    // Parts that a server may not offer leave a gap instead of an error.
    private fun <T> optional(load: () -> T): T? = try {
        load()
    } catch (e: ApiException) {
        if (e.status == 401) throw e else null
    } catch (e: IOException) {
        throw e
    }

    private fun objects(array: JSONArray?): List<JSONObject> =
        if (array == null) emptyList() else (0 until array.length()).mapNotNull(array::optJSONObject)

    private fun collage(json: JSONObject): Uri? =
        objects(json.optJSONArray("albums")).firstOrNull { it.optBoolean("hasCover") }
            ?.let { CoverProvider.uri(it.optLong("id"), it.optLong("coverRev")) }

    private fun tab(id: String, title: Int, icon: Int, playable: Int, browsable: Int): MediaItem {
        val extras = Bundle()
        extras.putInt(MediaConstants.EXTRAS_KEY_CONTENT_STYLE_PLAYABLE, playable)
        extras.putInt(MediaConstants.EXTRAS_KEY_CONTENT_STYLE_BROWSABLE, browsable)
        return item(id, context.getString(title), null, drawable(icon), browsable = true, extras = extras)
    }

    private fun drawable(id: Int): Uri =
        "android.resource://${context.packageName}/drawable/${context.resources.getResourceEntryName(id)}".toUri()

    // A folder holds songs, shown as a list.
    private fun folder(
        id: String,
        title: String,
        subtitle: String? = null,
        art: Uri? = null,
        type: Int = MediaMetadata.MEDIA_TYPE_PLAYLIST,
    ): MediaItem {
        val extras = Bundle()
        extras.putInt(MediaConstants.EXTRAS_KEY_CONTENT_STYLE_PLAYABLE, LIST)
        return item(id, title, subtitle, art, browsable = true, type = type, extras = extras)
    }

    // A row that plays.
    private fun row(id: String, title: String, subtitle: String?, art: Uri?, group: String? = null): MediaItem {
        val item = item(id, title, subtitle, art, browsable = false, extras = Bundle())
        return if (group == null) item else item.grouped(group)
    }

    private fun MediaItem.grouped(title: String): MediaItem {
        val extras = Bundle(mediaMetadata.extras ?: Bundle.EMPTY)
        extras.putString(MediaConstants.EXTRAS_KEY_CONTENT_STYLE_GROUP_TITLE, title)
        return buildUpon().setMediaMetadata(mediaMetadata.buildUpon().setExtras(extras).build()).build()
    }

    private fun item(
        id: String,
        title: String,
        subtitle: String?,
        art: Uri?,
        browsable: Boolean,
        type: Int = MediaMetadata.MEDIA_TYPE_PLAYLIST,
        extras: Bundle,
    ): MediaItem = MediaItem.Builder()
        .setMediaId(id)
        .setMediaMetadata(
            MediaMetadata.Builder()
                .setTitle(title)
                .setSubtitle(subtitle)
                .setArtist(subtitle)
                .setArtworkUri(art)
                .setIsBrowsable(browsable)
                .setIsPlayable(!browsable)
                .setMediaType(type)
                .setExtras(extras)
                .build(),
        )
        .build()

    companion object {
        const val ROOT = "root"
        const val HOME = "home"
        const val PLAYLISTS = "playlists"
        const val RADIOS = "radios"
        const val ALBUMS = "albums"
        const val LIKED = "liked"
        private const val MAX_LIKED = 5000
        private const val MAX_SONGS = 100
        private const val MAX_RECENT = 6
        private const val HISTORY = 100
        private val loaders = Executors.newCachedThreadPool()
        private const val LIST = MediaConstants.EXTRAS_VALUE_CONTENT_STYLE_LIST_ITEM
        private const val GRID = MediaConstants.EXTRAS_VALUE_CONTENT_STYLE_GRID_ITEM
    }
}
