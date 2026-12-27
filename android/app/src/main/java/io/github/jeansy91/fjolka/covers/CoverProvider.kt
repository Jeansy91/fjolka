package io.github.jeansy91.fjolka.covers

import android.content.ContentProvider
import android.content.ContentValues
import android.database.Cursor
import android.net.Uri
import android.os.ParcelFileDescriptor
import androidx.core.net.toUri
import io.github.jeansy91.fjolka.BuildConfig
import io.github.jeansy91.fjolka.Fjolka
import io.github.jeansy91.fjolka.data.Prefs
import java.io.File
import java.io.FileNotFoundException

/**
 * Pictures as content:// URIs: Android Auto and the notification can't send
 * the session cookie, so the app fetches or draws them. Read only, and only
 * numbers and fixed words, among them the names in [ThemeIcons]:
 *
 * - `/{albumId}/{rev}`: an album cover
 * - `/artist/{id}/{rev}`: an artist's photo
 * - `/collage/{albumId}/{rev}` four times: four covers in one
 * - `/mix/{palette}/{position}/{de|en}`: the tile of a daily mix
 * - `/theme/{palette}`: the tile of a theme with the playlist sign
 * - `/theme/{palette}/{icon}`: the tile of a theme with its icon
 *
 * Opened on binder threads, off the main thread.
 */
class CoverProvider : ContentProvider() {
    private var cache: CoverCache? = null

    override fun onCreate() = true

    private fun cache(): CoverCache = synchronized(this) {
        cache ?: CoverCache(
            File(context!!.cacheDir, "covers"), Fjolka.http(context!!),
            permanent = { album, rev -> Fjolka.store(context!!).cover(album, rev) },
        ) { Prefs(context!!).origin }
            .also { cache = it }
    }

    override fun openFile(uri: Uri, mode: String): ParcelFileDescriptor {
        if (mode != "r") throw FileNotFoundException("read only")
        val file = (if (uri.query == null) picture(uri.pathSegments) else null)
            ?: throw FileNotFoundException("no such picture")
        return ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY)
    }

    // Null: not an address of ours.
    private fun picture(segments: List<String>): File? {
        fun numbers(from: List<String>) = from.takeIf { all -> all.all(NUMBER::matches) }?.map(String::toLong)
        val rest = segments.drop(1)
        return when (segments.firstOrNull()) {
            ARTIST -> numbers(rest)?.takeIf { it.size == 2 }?.let { cache().artist(it[0], it[1]) }
            COLLAGE -> numbers(rest)?.takeIf { it.size == 8 }
                ?.let { all -> cache().collage(all.chunked(2).map { it[0] to it[1] }) }
            MIX -> {
                if (rest.size != 3 || !PALETTE.matches(rest[0]) || !POSITION.matches(rest[1]) || rest[2] !in LANGUAGES) return null
                val (palette, position, language) = rest
                cache().drawn("mix-$palette-$position-$language") {
                    Tiles.mix(context!!, palette.toInt(), position.toInt(), language, it)
                }
            }
            THEME -> {
                if (rest.size !in 1..2 || !PALETTE.matches(rest[0])) return null
                val palette = rest[0]
                val icon = rest.getOrNull(1)
                if (icon != null && icon !in ThemeIcons.PATHS) return null
                val name = if (icon == null) "theme-$palette" else "theme-$palette-$icon"
                cache().drawn(name) { Tiles.theme(context!!, palette.toInt(), icon, it) }
            }
            else -> numbers(segments)?.takeIf { it.size == 2 }?.let { cache().get(it[0], it[1]) }
        }
    }

    override fun getType(uri: Uri): String = when (uri.pathSegments.firstOrNull()) {
        MIX, THEME -> "image/png"
        COLLAGE -> "image/jpeg"
        else -> "image/webp"
    }

    override fun query(uri: Uri, projection: Array<out String>?, selection: String?, args: Array<out String>?, order: String?): Cursor? = null
    override fun insert(uri: Uri, values: ContentValues?): Uri? = null
    override fun update(uri: Uri, values: ContentValues?, selection: String?, args: Array<out String>?) = 0
    override fun delete(uri: Uri, selection: String?, args: Array<out String>?) = 0

    companion object {
        private val NUMBER = Regex("[0-9]{1,18}")

        private const val ARTIST = "artist"
        private const val COLLAGE = "collage"
        private const val MIX = "mix"
        private const val THEME = "theme"
        private val PALETTE = Regex("[0-5]")
        private val POSITION = Regex("[1-9][0-9]?")
        private val LANGUAGES = setOf("de", "en")

        private fun of(path: String): Uri = "content://${BuildConfig.APPLICATION_ID}.covers/$path".toUri()

        fun uri(albumId: Long, rev: Long): Uri = of("$albumId/$rev")

        fun artist(id: Long, rev: Long): Uri = of("$ARTIST/$id/$rev")

        /** Four albums with their cover revisions. */
        fun collage(albums: List<Pair<Long, Long>>): Uri =
            of("$COLLAGE/" + albums.joinToString("/") { (id, rev) -> "$id/$rev" })

        fun mix(palette: Int, position: Int, language: String): Uri = of("$MIX/$palette/$position/$language")

        /** An icon this version does not know (or none) gives the plain tile. */
        fun theme(palette: Int, icon: String? = null): Uri =
            of("$THEME/$palette" + if (icon != null && icon in ThemeIcons.PATHS) "/$icon" else "")
    }
}
