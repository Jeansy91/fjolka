@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka.service

import android.content.Context
import android.net.Uri
import android.os.Bundle
import androidx.media3.common.MediaItem
import androidx.media3.common.MediaMetadata
import androidx.media3.session.MediaConstants
import io.github.jeansy91.fjolka.R
import io.github.jeansy91.fjolka.covers.CoverProvider
import io.github.jeansy91.fjolka.covers.Tiles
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
 * driving: few taps, little to read. IDs: `resume` (the stored queue, see
 * [LibraryCallback]), `mix/{id}`, `theme/{id}`, `radio/{artist|track}/{id}`,
 * `artist/{id}`, `…/play` and `…/shuffle` play at once; `playlist/{id}`,
 * `album/{id}` and `liked` open and hold `…/shuffle` and
 * `…/track/{trackId}/{position}`; `albums/artist/{id}` holds an artist's albums.
 * Contexts are those of the web app. Blocking: not for the main thread.
 */
class BrowseTree(private val context: Context, private val api: Api, private val range: () -> Int) {
    fun root(): MediaItem = folder(ROOT, context.getString(R.string.app_name))

    fun tabs(): List<MediaItem> = listOf(
        tab(HOME, R.string.tab_home, R.drawable.ic_tab_home, playable = GRID, browsable = GRID),
        tab(DISCOVER, R.string.tab_discover, R.drawable.ic_tab_discover, playable = GRID, browsable = GRID),
        tab(PLAYLISTS, R.string.tab_playlists, R.drawable.ic_tab_playlists, playable = LIST, browsable = GRID),
        tab(ALBUMS, R.string.tab_albums, R.drawable.ic_tab_albums, playable = LIST, browsable = GRID),
    )

    /** `queued` is the current song of the stored queue, which only the main thread can tell. */
    fun children(id: String, queued: Track? = null): List<MediaItem> = when {
        id == ROOT -> tabs()
        id == HOME -> home(queued)
        id == DISCOVER -> discover()
        id == PLAYLISTS -> playlists()
        id == ALBUMS -> albums()
        id.startsWith(MediaItems.ARTIST_ALBUMS) ->
            artistAlbums(id.removePrefix(MediaItems.ARTIST_ALBUMS).toLongOrNull() ?: throw ApiException(404))
        else -> {
            val list = list(id) ?: throw ApiException(404)
            // Hosts cut long lists anyway; playing one still plays all of it.
            val inOrder = list.first.take(MAX_SONGS).mapIndexed { i, track ->
                MediaItem.Builder()
                    .setMediaId("$id/track/${track.id}/$i")
                    .setMediaMetadata(MediaItems.metadata(track).build())
                    .build()
            }.titled(R.string.in_order)
            if (inOrder.isEmpty()) {
                inOrder
            } else {
                val count = plural(R.plurals.song_count, list.first.size)
                listOf(row("$id/shuffle", context.getString(R.string.shuffle_play), count, drawable(R.drawable.ic_shuffle))) + inOrder
            }
        }
    }

    /** The item of an ID that can be asked for by itself; null for every other. */
    fun item(id: String): MediaItem? {
        if (id == ROOT) return root()
        tabs().firstOrNull { it.mediaId == id }?.let { return it }
        fun number(prefix: String) = if (id.startsWith(prefix)) id.removePrefix(prefix).toLongOrNull() else null
        number(MediaItems.ALBUM)?.let { return album(api.get("/api/albums/$it")) }
        number(MediaItems.ARTIST_ALBUMS)?.let { return artistFolder(api.get("/api/artists/$it")) }
        return null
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

    private fun history(): List<JSONObject> = objects(api.get("/api/plays?limit=$HISTORY").optJSONArray("items"))

    // The start page: what plays at once, the daily mixes, what was heard lately.
    private fun home(queued: Track?): List<MediaItem> {
        // Side by side: the car waits for all of them.
        val history = load(::history)
        val mixList = load { objects(api.get("/api/mixes").optJSONArray("items")) }
        val themeList = load { themes() }
        val own = load { objects(api.get("/api/playlists").optJSONArray("items")) }
        val shared = load { objects(api.get("/api/playlists/shared").optJSONArray("items")) }
        // Also answered by the downloads, unlike the count of the likes.
        val likes = load { objects(api.get("/api/likes?limit=1").optJSONArray("items")) }
        val plays = history.value().orEmpty()
        val mixes = mixList.value().orEmpty()
        val playlists = (own.value().orEmpty() + shared.value().orEmpty()).associateBy { it.optLong("id") }
        val themes = themeRows(themeList.value()).associateBy { it.mediaId }

        val quick = mutableListOf<MediaItem>()
        if (queued != null) quick += row(RESUME, context.getString(R.string.resume), queued.title, cover(queued))
        mixes.firstOrNull { it.optString("kind") == "discovery" }?.let {
            quick += row("mix/${it.optLong("id")}", mixTitle(it), null, drawable(R.drawable.ic_tile_discovery))
        }
        if (!likes.value().isNullOrEmpty()) {
            quick += row(
                "$LIKED/shuffle", context.getString(R.string.liked_songs), context.getString(R.string.shuffle),
                drawable(R.drawable.ic_liked),
            )
        }
        val seed = queued ?: plays.firstNotNullOfOrNull { Track.from(it.optJSONObject("track")) }
        // A radio needs the server.
        if (seed != null && !api.unreachable) {
            quick += row(
                "radio/track/${seed.id}", context.getString(R.string.song_radio),
                context.getString(R.string.like_song, seed.title), drawable(R.drawable.ic_tile_radio),
            )
        }
        val daily = mixes.filter { it.optString("kind") == "daily" }.map(::dailyMix)
        // Nothing twice on one page.
        val above = (quick + daily).mapTo(HashSet()) { it.mediaId }
        return quick.titled(R.string.quick_start) + daily.titled(R.string.your_mixes) +
            recent(plays, playlists, themes, above).titled(R.string.recently_played)
    }

    private fun mixTitle(mix: JSONObject): String = if (mix.optString("kind") == "discovery") {
        context.getString(R.string.discovery_mix)
    } else {
        context.getString(R.string.daily_mix, mix.optInt("position"))
    }

    private fun dailyMix(mix: JSONObject): MediaItem {
        val artists = objects(mix.optJSONArray("artists")).joinToString(", ") { it.optString("name") }
        val position = mix.optInt("position").coerceIn(1, 99)
        val palette = Math.floorMod(mix.optInt("palette", position - 1), Tiles.PALETTES)
        return row("mix/${mix.optLong("id")}", mixTitle(mix), artists, CoverProvider.mix(palette, position, lang))
    }

    private fun themes(): JSONObject = api.get("/api/themes?lang=$lang")

    // The colours take turns, so that neighbours differ.
    private fun themeRows(themes: JSONObject?): List<MediaItem> =
        (objects(themes?.optJSONArray("forYou")) + objects(themes?.optJSONArray("mine"))).mapIndexed { i, theme ->
            val art = CoverProvider.theme(i % Tiles.PALETTES, theme.optString("icon"))
            row("theme/${theme.optLong("id")}", theme.optString("name"), null, art)
        }

    private fun discover(): List<MediaItem> {
        val themeList = load { themes() }
        val stationList = loadExtra { api.get("/api/radio/stations") }
        val themes = themeRows(themeList.value())
        val stations = stationList.value()
        fun group(key: String, title: Int) = objects(stations?.optJSONArray(key)).mapNotNull { station ->
            val artist = station.optJSONObject("artist") ?: return@mapNotNull null
            val like = station.optJSONObject("reason")?.optString("artistName").orEmpty()
            val subtitle = if (key == "fresh" && like.isNotEmpty()) context.getString(R.string.similar_to, like) else null
            row("radio/artist/${artist.optLong("id")}", artist.optString("name"), subtitle, artistArt(artist))
        }.titled(title)
        return themes.titled(R.string.themes) + group("fresh", R.string.radios_fresh) +
            group("top", R.string.radios_top) + group("liked", R.string.radios_liked)
    }

    /**
     * The last things played, newest first, from the history. A play that
     * doesn't say what it was started from (an older server doesn't either)
     * stands for its album. What is gone is left out, and what is `above`;
     * mixes and liked songs have their place there.
     */
    private fun recent(
        plays: List<JSONObject>,
        playlists: Map<Long, JSONObject>,
        themes: Map<String, MediaItem>,
        above: Set<String>,
    ): List<MediaItem> {
        val heard = plays.mapNotNull { play ->
            val track = Track.from(play.optJSONObject("track")) ?: return@mapNotNull null
            val from = play.optString("context")
            val kind = from.substringBefore(':')
            if (from == LIKED || kind == "mix") return@mapNotNull null
            val known = kind in listOf("playlist", "album", "theme", "artist", "radio")
            (if (known) from else "album:${track.albumId}") to track
        }
        // All songs of a context: any of them may be the one that names it.
        val songs = heard.groupBy({ it.first }, { it.second })
        return songs.entries.asSequence().mapNotNull { (from, tracks) ->
            val parts = from.split(':')
            val number = parts.last().toLongOrNull() ?: 0
            when (parts[0]) {
                "theme" -> themes["theme/$number"]
                "playlist" -> playlists[number]?.let { row("playlist/$number/play", it.optString("name"), null, playlistArt(it)) }
                "album" -> tracks.firstOrNull { it.albumId == number }
                    ?.let { row("album/$number/play", it.albumTitle, it.artist, cover(it)) }
                "artist" -> tracks.firstOrNull { it.artistId == number }
                    ?.let { row("artist/$number", it.artist, null, cover(it)) }
                "radio" -> if (api.unreachable) null else radioRow(parts.getOrNull(1), number, tracks)
                else -> null
            }
        }.filterNot { it.mediaId in above }.distinctBy { it.mediaId }.take(MAX_RECENT).toList()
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
        return row("radio/artist/$seed", artist.optString("name"), radio, artistCover(artist))
    }

    private fun cover(track: Track): Uri? = if (track.hasCover) CoverProvider.uri(track.albumId, track.coverRev) else null

    private fun <T : Any> load(request: () -> T): Future<T?> = loaders.submit(Callable { optional(request) })

    private fun <T : Any> loadExtra(request: () -> T): Future<T?> = loaders.submit(Callable { extra(request) })

    // Offline and signed out fail the whole page, as for every other one.
    private fun <T> Future<T>.value(): T = try {
        get()
    } catch (e: ExecutionException) {
        throw e.cause ?: e
    }

    private fun playlists(): List<MediaItem> {
        val ownList = load { api.get("/api/playlists") }
        val sharedList = loadExtra { api.get("/api/playlists/shared") }
        val history = load(::history)
        val summary = loadExtra { api.get("/api/likes/summary") }
        fun songs(count: Int) = plural(R.plurals.song_count, count)
        fun playlist(list: JSONObject): MediaItem {
            val subtitle = if (!list.optBoolean("own", true)) {
                list.optString("owner")
            } else {
                list.optInt("songCount", -1).takeIf { it >= 0 }?.let(::songs)
            }
            return folder("playlist/${list.optLong("id")}", list.optString("name"), subtitle, playlistArt(list))
        }
        val own = objects((ownList.value() ?: throw ApiException(404)).optJSONArray("items")).map(::playlist)
        val shared = objects(sharedList.value()?.optJSONArray("items")).map(::playlist)
        val liked = folder(
            LIKED, context.getString(R.string.liked_songs), summary.value()?.let { if (it.has("total")) songs(it.optInt("total")) else null },
            drawable(R.drawable.ic_liked),
        )
        val byId = (own + shared + liked).associateBy { it.mediaId }
        var recent = history.value().orEmpty().asSequence()
            .mapNotNull { byId[it.optString("context").replaceFirst(':', '/')] }
            // Albums and the like aren't listed here.
            .distinctBy { it.mediaId }.take(MAX_GROUP).toList()
        if (liked in recent) recent = listOf(liked) + (recent - liked)
        val mine = (if (liked in recent) own else listOf(liked) + own).filterNot { it in recent }
        return recent.titled(R.string.recently_played) + mine.titled(R.string.your_playlists) +
            shared.filterNot { it in recent }.titled(R.string.shared_playlists)
    }

    private fun albums(): List<MediaItem> {
        val history = load(::history)
        val newest = load { objects(api.get("/api/albums?sort=recent&limit=$NEWEST").optJSONArray("items")) }
        val stationList = loadExtra { api.get("/api/radio/stations") }
        val again = loadExtra { objects(api.get("/api/discover/rediscover?limit=$MAX_GROUP").optJSONArray("items")) }
        val recent = history.value().orEmpty().mapNotNull { Track.from(it.optJSONObject("track")) }
            .distinctBy { it.albumId }.take(MAX_GROUP)
            .map { folder("album/${it.albumId}", it.albumTitle, it.artist, cover(it), MediaMetadata.MEDIA_TYPE_ALBUM) }
        val added = newest.value().orEmpty().map(::album)
        val stations = stationList.value()
        val artists = if (stations != null) {
            objects(stations.optJSONArray("top")).mapNotNull { it.optJSONObject("artist") }
        } else if (api.unreachable) {
            // Without the server: those on the phone.
            objects(optional { api.get("/api/artists") }?.optJSONArray("items"))
        } else {
            emptyList()
        }
        // Somebody who is only on compilations has no albums to open.
        val byArtist = artists.filter { it.optInt("albumCount") > 0 }.take(MAX_ARTISTS).map(::artistFolder)
        val rediscovered = again.value().orEmpty().mapNotNull { it.optJSONObject("album") }.map(::album)
        // Nothing twice on one page.
        return (
            recent.titled(R.string.recently_played) + added.titled(R.string.new_in_library) +
                byArtist.titled(R.string.by_artist) + rediscovered.titled(R.string.rediscover)
            ).distinctBy { it.mediaId }
    }

    private fun artistFolder(artist: JSONObject): MediaItem = folder(
        "${MediaItems.ARTIST_ALBUMS}${artist.optLong("id")}",
        artist.optString("name"),
        artist.optInt("albumCount").takeIf { it > 0 }?.let { plural(R.plurals.album_count, it) },
        artistArt(artist),
        MediaMetadata.MEDIA_TYPE_ARTIST,
        holdsAlbums = true,
    )

    // Newest first; those without a year last.
    private fun artistAlbums(id: Long): List<MediaItem> {
        val artist = api.get("/api/artists/$id")
        val albums = objects(artist.optJSONArray("albums"))
            .sortedByDescending { it.optInt("year") }
            .map { album(it, it.optInt("year").takeIf { year -> year > 0 }?.toString()) }
        if (albums.isNotEmpty()) return albums
        // Only on compilations: the link of a playing song still leads to something.
        val songs = artist.optInt("trackCount").takeIf { it > 0 }?.let { plural(R.plurals.song_count, it) }
        return listOf(row("artist/$id", artist.optString("name"), songs, artistArt(artist)))
    }

    private fun album(album: JSONObject): MediaItem = album(album, album.optJSONObject("artist")?.optString("name"))

    private fun album(album: JSONObject, subtitle: String?): MediaItem = folder(
        "${MediaItems.ALBUM}${album.optLong("id")}",
        album.optString("title"),
        subtitle,
        if (album.optBoolean("hasCover")) CoverProvider.uri(album.optLong("id"), album.optLong("coverRev")) else null,
        MediaMetadata.MEDIA_TYPE_ALBUM,
    )

    /** What the queue of `from` is called; null if unknown. */
    fun name(from: String, radio: Radio?): String? {
        if (from == LIKED) return context.getString(R.string.liked_songs)
        val kind = from.substringBefore(':')
        if (kind == "radio") return radio?.label?.ifEmpty { null }
        val id = from.substringAfter(':').toLongOrNull() ?: return null
        val (path, field) = when (kind) {
            "playlist" -> "playlists/$id" to "name"
            "album" -> "albums/$id" to "title"
            "artist" -> "artists/$id" to "name"
            "theme" -> "themes/$id?lang=$lang" to "name"
            "mix" -> "mixes/$id" to "kind"
            else -> return null
        }
        val found = api.get("/api/$path")
        val value = found.optString(field).ifEmpty { return null }
        return if (kind == "mix") mixTitle(found) else value
    }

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
        val artists = objects(found.optJSONArray("artists")).take(MAX_FOUND_ARTISTS).map { a ->
            row("artist/${a.optLong("id")}", a.optString("name"), context.getString(R.string.artist), artistArt(a))
        }
        val albums = objects(found.optJSONArray("albums")).take(MAX_FOUND_ALBUMS).map { a ->
            val by = a.optJSONObject("artist")?.optString("name").orEmpty()
            album(a, if (by.isEmpty()) context.getString(R.string.album) else context.getString(R.string.album_by, by))
        }
        // Results have no parent whose style would hold: each says how it is shown.
        return (artists + albums).map { it.styled(GRID) }.titled(R.string.search_artists_albums) +
            tracks.map { it.styled(LIST) }.titled(R.string.search_songs)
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

    // For parts the downloads can't answer: without the server they leave a gap too.
    private fun <T> extra(load: () -> T): T? = if (api.unreachable) {
        null
    } else {
        try {
            optional(load)
        } catch (e: ApiException) {
            throw e
        } catch (_: IOException) {
            null
        }
    }

    private fun plural(id: Int, count: Int): String = context.resources.getQuantityString(id, count, count)

    private fun objects(array: JSONArray?): List<JSONObject> =
        if (array == null) emptyList() else (0 until array.length()).mapNotNull(array::optJSONObject)

    // Four covers tell playlists apart better than one.
    private fun playlistArt(list: JSONObject): Uri? {
        val covers = objects(list.optJSONArray("albums")).filter { it.optBoolean("hasCover") }
            .map { it.optLong("id") to it.optLong("coverRev") }.distinctBy { it.first }
        return if (covers.size >= 4) {
            CoverProvider.collage(covers.take(4))
        } else {
            covers.firstOrNull()?.let { CoverProvider.uri(it.first, it.second) }
        }
    }

    // The photo, else the cover of one of the albums.
    private fun artistArt(artist: JSONObject): Uri? = if (artist.optBoolean("hasImage")) {
        CoverProvider.artist(artist.optLong("id"), artist.optLong("imageRev"))
    } else {
        artistCover(artist)
    }

    private fun artistCover(artist: JSONObject): Uri? =
        artist.optLong("coverAlbumId").takeIf { it > 0 }?.let { CoverProvider.uri(it, artist.optLong("coverRev")) }

    private fun tab(id: String, title: Int, icon: Int, playable: Int, browsable: Int): MediaItem {
        val extras = Bundle()
        extras.putInt(MediaConstants.EXTRAS_KEY_CONTENT_STYLE_PLAYABLE, playable)
        extras.putInt(MediaConstants.EXTRAS_KEY_CONTENT_STYLE_BROWSABLE, browsable)
        return item(id, context.getString(title), null, drawable(icon), browsable = true, extras = extras)
    }

    private fun drawable(id: Int): Uri = MediaItems.drawable(context, id)

    // A folder holds songs, shown as a list.
    private fun folder(
        id: String,
        title: String,
        subtitle: String? = null,
        art: Uri? = null,
        type: Int = MediaMetadata.MEDIA_TYPE_PLAYLIST,
        holdsAlbums: Boolean = false,
    ): MediaItem {
        val extras = Bundle()
        extras.putInt(MediaConstants.EXTRAS_KEY_CONTENT_STYLE_PLAYABLE, LIST)
        if (holdsAlbums) extras.putInt(MediaConstants.EXTRAS_KEY_CONTENT_STYLE_BROWSABLE, GRID)
        return item(id, title, subtitle, art, browsable = true, type = type, extras = extras)
    }

    // A row that plays.
    private fun row(id: String, title: String, subtitle: String?, art: Uri?): MediaItem =
        item(id, title, subtitle, art, browsable = false, extras = Bundle())

    private fun List<MediaItem>.titled(title: Int): List<MediaItem> = map { it.grouped(context.getString(title)) }

    private fun MediaItem.grouped(title: String): MediaItem =
        withExtras { putString(MediaConstants.EXTRAS_KEY_CONTENT_STYLE_GROUP_TITLE, title) }

    private fun MediaItem.styled(style: Int): MediaItem =
        withExtras { putInt(MediaConstants.EXTRAS_KEY_CONTENT_STYLE_SINGLE_ITEM, style) }

    private fun MediaItem.withExtras(add: Bundle.() -> Unit): MediaItem {
        val extras = Bundle(mediaMetadata.extras ?: Bundle.EMPTY).apply(add)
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
        const val DISCOVER = "discover"
        const val PLAYLISTS = "playlists"
        const val ALBUMS = "albums"
        const val LIKED = "liked"
        const val RESUME = "resume"
        private const val MAX_GROUP = 4
        private const val NEWEST = 8
        private const val MAX_ARTISTS = 8
        private const val MAX_FOUND_ARTISTS = 3
        private const val MAX_FOUND_ALBUMS = 5
        private const val MAX_LIKED = 5000
        private const val MAX_SONGS = 100
        private const val MAX_RECENT = 6
        private const val HISTORY = 100
        private val loaders = Executors.newCachedThreadPool()
        private const val LIST = MediaConstants.EXTRAS_VALUE_CONTENT_STYLE_LIST_ITEM
        private const val GRID = MediaConstants.EXTRAS_VALUE_CONTENT_STYLE_GRID_ITEM
    }
}
