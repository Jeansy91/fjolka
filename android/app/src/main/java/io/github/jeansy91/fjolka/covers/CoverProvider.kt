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
 * Album covers as content:// URIs: Android Auto and the notification can't send
 * the session cookie, so the app fetches them. Read only, and only
 * `/{albumId}/{rev}` with numbers. Opened on binder threads, off the main thread.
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
        val segments = uri.pathSegments
        if (segments.size != 2 || !segments.all { NUMBER.matches(it) } || uri.query != null) {
            throw FileNotFoundException("no such cover")
        }
        val file = cache().get(segments[0].toLong(), segments[1].toLong())
        return ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY)
    }

    override fun getType(uri: Uri): String = "image/webp"
    override fun query(uri: Uri, projection: Array<out String>?, selection: String?, args: Array<out String>?, order: String?): Cursor? = null
    override fun insert(uri: Uri, values: ContentValues?): Uri? = null
    override fun update(uri: Uri, values: ContentValues?, selection: String?, args: Array<out String>?) = 0
    override fun delete(uri: Uri, selection: String?, args: Array<out String>?) = 0

    companion object {
        private val NUMBER = Regex("[0-9]{1,18}")

        fun uri(albumId: Long, rev: Long): Uri =
            "content://${BuildConfig.APPLICATION_ID}.covers/$albumId/$rev".toUri()
    }
}
