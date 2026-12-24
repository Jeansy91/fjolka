package io.github.jeansy91.fjolka.covers

import android.webkit.WebResourceResponse
import androidx.core.net.toUri
import io.github.jeansy91.fjolka.net.ServerAddress
import io.github.jeansy91.fjolka.net.ServerHttp
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.HttpURLConnection
import java.security.MessageDigest
import java.util.concurrent.Executor

/**
 * The covers and artist images of the page on disk (docs/android.md, "Images
 * of the page"): the WebView's own cache is too small to keep them. At most
 * `limit` bytes; the least recently used go first. Nothing here is for the
 * main thread, except [clear].
 *
 * Per image a file with the bytes, last modified when it was used, and a
 * `.meta` file, last modified when the server last said it is current.
 */
class PageImages(
    private val dir: File,
    private val http: ServerHttp,
    private val origin: () -> String?,
    private val offline: () -> Boolean,
    /** For asking the server whether a stored image is still current. */
    private val worker: Executor,
    private val limit: Long = 200L * 1024 * 1024,
) {
    private data class Image(val kind: String, val id: Long, val size: Int, val rev: Long)

    // Name to bytes, the least recently used first.
    private val index = LinkedHashMap<String, Long>(16, 0.75f, true)
    private var total = 0L
    private var loaded = false
    /** Grows with each [clear]: what began before is not stored. */
    private var generation = 0
    private val checking = HashSet<String>()

    /**
     * Null: let the WebView do the request. Doesn't wait for the network: an
     * image that isn't stored is fetched while the WebView reads it.
     */
    fun intercept(method: String, url: String, headers: Map<String, String>): WebResourceResponse? {
        val server = origin() ?: return null
        if (method != "GET" || headers.keys.any { it.equals("Range", ignoreCase = true) }) return null
        if (!ServerAddress.sameOrigin(url, server)) return null
        val image = parse(url) ?: return null
        val name = name(server, image)
        val address = "$server/api/${image.kind}/${image.id}/${if (image.kind == ALBUMS) "cover" else "image"}" +
            "?size=${image.size}&v=${image.rev}"
        val started = synchronized(this) {
            load()
            generation
        }
        return hit(address, name, started) ?: response("image/webp", DAY_CONTROL, Download(address, name, started))
    }

    /** A stored album cover of this revision, the largest there is. */
    fun stored(albumId: Long, rev: Long): File? {
        val server = origin() ?: return null
        return SIZES.asReversed().firstNotNullOfOrNull { size ->
            val name = name(server, Image(ALBUMS, albumId, size, rev))
            File(dir, name).takeIf { it.isFile && meta(name).isFile }
        }
    }

    /** Signed out or another server. Quick enough for the main thread. */
    fun clear() {
        val old = File(dir.path + OLD + System.nanoTime())
        synchronized(this) {
            generation++
            index.clear()
            total = 0
            loaded = true
            // Renamed at once, deleted later.
            if (dir.exists() && !dir.renameTo(old)) dir.deleteRecursively()
        }
        worker.execute { old.deleteRecursively() }
    }

    private fun parse(url: String): Image? {
        val uri = url.toUri()
        val path = PATH.matchEntire(uri.encodedPath.orEmpty()) ?: return null
        val query = uri.encodedQuery.orEmpty()
        val (size, rev) = SIZE_FIRST.matchEntire(query)?.destructured?.let { (size, rev) -> size to rev }
            ?: REV_FIRST.matchEntire(query)?.destructured?.let { (rev, size) -> size to rev }
            ?: return null
        val (albumId, artistId) = path.destructured
        val kind = if (albumId.isNotEmpty()) ALBUMS else ARTISTS
        return Image(kind, albumId.ifEmpty { artistId }.toLong(), size.toInt(), rev.toLong())
    }

    // Album IDs of different servers mean different albums.
    private fun name(server: String, image: Image) = MessageDigest.getInstance("SHA-256")
        .digest("$server\n${image.kind}\n${image.id}\n${image.size}\n${image.rev}".toByteArray())
        .joinToString("") { "%02x".format(it) }

    private fun meta(name: String) = File(dir, name + META)

    private fun response(type: String, cacheControl: String, body: InputStream) =
        WebResourceResponse(type, null, 200, "OK", mapOf("Cache-Control" to cacheControl), body)

    private fun hit(url: String, name: String, started: Int): WebResourceResponse? {
        val file = File(dir, name)
        val meta = meta(name)
        val lines: List<String>
        val checked: Long
        val type: String
        val body: InputStream
        try {
            lines = meta.readLines()
            checked = meta.lastModified()
            type = file.inputStream().use(::sniff)
            body = file.inputStream()
        } catch (_: IOException) {
            // Never stored, or the system has emptied the cache.
            synchronized(this) { forget(name) }
            return null
        }
        synchronized(this) { keep(name, file.length()) }
        file.setLastModified(System.currentTimeMillis())
        val immutable = lines.firstOrNull() == "true"
        if (!immutable && System.currentTimeMillis() - checked > DAY_MS) {
            revalidate(url, name, lines.getOrNull(1).orEmpty(), started)
        }
        return response(type, if (immutable) IMMUTABLE_CONTROL else DAY_CONTROL, body)
    }

    private fun sniff(input: InputStream): String {
        val head = ByteArray(2)
        val n = input.read(head)
        return when {
            n == 2 && head[0] == 0xFF.toByte() && head[1] == 0xD8.toByte() -> "image/jpeg"
            n == 2 && head[0] == 0x89.toByte() && head[1] == 'P'.code.toByte() -> "image/png"
            else -> "image/webp"
        }
    }

    // A cover in the music folder can change without a new revision.
    private fun revalidate(url: String, name: String, etag: String, started: Int) {
        if (offline() || !synchronized(checking) { checking.add(name) }) return
        worker.execute {
            val headers = if (etag.isEmpty()) emptyMap() else mapOf("If-None-Match" to etag)
            val download = Download(url, name, started, headers)
            try {
                download.use { it.copyTo(NOWHERE) }
            } catch (_: IOException) {
                synchronized(this) {
                    if (generation != started) return@synchronized
                    when (download.status) {
                        304 -> meta(name).setLastModified(System.currentTimeMillis())
                        404 -> remove(name)
                    }
                }
            } finally {
                synchronized(checking) { checking.remove(name) }
            }
        }
    }

    // The index, from the files; before the first use.
    private fun load() {
        if (loaded) return
        loaded = true
        // What a process that was killed left behind.
        dir.parentFile?.listFiles()?.filter { it.name.startsWith(dir.name + OLD) }?.forEach { it.deleteRecursively() }
        val files = dir.listFiles()?.associateBy { it.name } ?: return
        val whole = files.values.filter { NAME.matches(it.name) && it.name + META in files }
        whole.sortedBy { it.lastModified() }.forEach { keep(it.name, it.length()) }
        val kept = whole.flatMap { listOf(it.name, it.name + META) }.toSet()
        files.values.filter { it.name !in kept }.forEach { it.delete() }
    }

    private fun keep(name: String, bytes: Long) {
        total += bytes - (index.put(name, bytes) ?: 0)
    }

    private fun forget(name: String) {
        total -= index.remove(name) ?: 0
    }

    private fun remove(name: String) {
        File(dir, name).delete()
        meta(name).delete()
        forget(name)
    }

    // In batches, so that not every new image deletes one.
    private fun trim() {
        if (total <= limit) return
        val oldest = index.entries.iterator()
        while (total > limit / 10 * 9 && oldest.hasNext()) {
            val (name, bytes) = oldest.next()
            File(dir, name).delete()
            meta(name).delete()
            total -= bytes
            oldest.remove()
        }
    }

    @Synchronized
    private fun commit(part: File, name: String, started: Int, immutable: Boolean, etag: String) {
        if (generation != started) return
        try {
            meta(name).writeText("$immutable\n$etag")
        } catch (_: IOException) {
            return
        }
        val file = File(dir, name)
        val bytes = part.length()
        if (!part.renameTo(file)) return
        keep(name, bytes)
        trim()
    }

    /**
     * The image from the server, stored on the way if it arrives whole. It
     * connects when first used, on the reader's thread. Anything but an image
     * with status 200 is an IOException: the WebView then reports the image as
     * failed.
     */
    private inner class Download(
        private val url: String,
        private val name: String,
        private val started: Int,
        private val headers: Map<String, String> = emptyMap(),
    ) : InputStream() {
        var status = 0
            private set
        private var connection: HttpURLConnection? = null
        private var input: InputStream? = null
        private var part: File? = null
        private var out: OutputStream? = null
        private var length = -1L
        private var received = 0L
        private var complete = false
        private var failure: IOException? = null
        private var closed = false

        private fun open(): InputStream {
            failure?.let { throw it }
            if (closed) throw IOException("closed")
            input?.let { return it }
            try {
                val connection = http.open(url, headers = headers).also { connection = it }
                status = connection.responseCode
                if (status != 200) throw IOException("no image: $status")
                if (connection.contentType?.startsWith("image/") != true) throw IOException("not an image")
                length = connection.contentLengthLong
                val stream = connection.inputStream.also { input = it }
                startPart()
                return stream
            } catch (e: Exception) {
                throw fail(e)
            }
        }

        // Without room for it the page still gets the image.
        private fun startPart() {
            if (length > MAX_IMAGE) return
            try {
                dir.mkdirs()
                val file = File.createTempFile("part", null, dir).also { part = it }
                out = file.outputStream()
            } catch (_: IOException) {
                discard()
            }
        }

        private fun fail(cause: Exception): IOException {
            val e = cause as? IOException ?: IOException(cause)
            failure = e
            discard()
            connection?.disconnect()
            return e
        }

        private fun discard() {
            try {
                out?.close()
            } catch (_: IOException) {
                // It is deleted anyway.
            }
            out = null
            part?.delete()
            part = null
        }

        private fun finish() {
            complete = true
            val file = part ?: return
            try {
                out?.close()
                if (received > 0) {
                    commit(file, name, started, immutable(), connection?.getHeaderField("ETag").orEmpty())
                }
            } catch (_: IOException) {
                // Not stored.
            }
            discard()
        }

        private fun immutable() = connection?.getHeaderField("Cache-Control").orEmpty().contains("immutable")

        // No length: the WebView would take what is here now for the whole.
        @Synchronized
        override fun available(): Int {
            open()
            return 0
        }

        @Synchronized
        override fun read(): Int {
            val one = ByteArray(1)
            return if (read(one, 0, 1) < 0) -1 else one[0].toInt() and 0xFF
        }

        @Synchronized
        override fun read(b: ByteArray, off: Int, len: Int): Int {
            val stream = open()
            if (len == 0) return 0
            val n = try {
                stream.read(b, off, len)
            } catch (e: Exception) {
                throw fail(e)
            }
            if (n < 0) {
                if (received < length) throw fail(IOException("image cut off"))
                if (!complete) finish()
                return -1
            }
            received += n
            if (received > MAX_IMAGE) discard()
            try {
                out?.write(b, off, n)
            } catch (_: IOException) {
                discard()
            }
            // All of it: not every reader asks for the end.
            if (!complete && length >= 0 && received >= length) finish()
            return n
        }

        @Synchronized
        override fun close() {
            if (closed) return
            closed = true
            discard()
            if (complete) input?.close() else connection?.disconnect()
        }
    }

    private companion object {
        const val ALBUMS = "albums"
        const val ARTISTS = "artists"
        const val META = ".meta"
        const val OLD = ".old-"
        const val MAX_IMAGE = 10L * 1024 * 1024
        const val DAY_MS = 24L * 60 * 60 * 1000
        const val DAY_CONTROL = "private, max-age=86400"
        const val IMMUTABLE_CONTROL = "private, max-age=31536000, immutable"
        val SIZES = listOf(64, 128, 256, 512)
        val PATH = Regex("/api/(?:albums/([0-9]{1,18})/cover|artists/([0-9]{1,18})/image)")
        val SIZE_FIRST = Regex("size=(64|128|256|512)&v=([0-9]{1,18})")
        val REV_FIRST = Regex("v=([0-9]{1,18})&size=(64|128|256|512)")
        val NAME = Regex("[0-9a-f]{64}")
        val NOWHERE = object : OutputStream() {
            override fun write(b: Int) = Unit
            override fun write(b: ByteArray, off: Int, len: Int) = Unit
        }
    }
}
