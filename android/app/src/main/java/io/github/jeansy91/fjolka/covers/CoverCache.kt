package io.github.jeansy91.fjolka.covers

import io.github.jeansy91.fjolka.net.ServerHttp
import java.io.File
import java.io.FileNotFoundException
import java.io.IOException
import java.io.InputStream

/** Covers on disk, at most `limit` bytes; the least recently used go first. */
class CoverCache(
    private val dir: File,
    private val http: ServerHttp,
    private val limit: Long = 50L * 1024 * 1024,
    /** The covers kept with the downloads; they come first. */
    private val permanent: (Long, Long) -> File? = { _, _ -> null },
    private val origin: () -> String?,
) {
    /** A cover that is on the phone already, without asking the server. */
    fun cached(albumId: Long, rev: Long): File? =
        permanent(albumId, rev) ?: origin()?.let { File(dir, name(it, "$albumId-$rev")) }?.takeIf { it.isFile }

    // IDs of different servers mean different things.
    private fun name(server: String, what: String) = "${Integer.toHexString(server.hashCode())}-$what"

    fun get(albumId: Long, rev: Long): File = permanent(albumId, rev)
        ?: stored("$albumId-$rev") { server, part -> fetch("$server/api/albums/$albumId/cover?size=512&v=$rev", part) }

    fun artist(id: Long, rev: Long): File =
        stored("artist-$id-$rev") { server, part -> fetch("$server/api/artists/$id/image?size=512&v=$rev", part) }

    /**
     * Four covers in one picture. If one of them can't be had, the first that
     * can, and the picture is tried again next time.
     */
    fun collage(albums: List<Pair<Long, Long>>): File {
        val what = "collage-" + albums.joinToString("-") { (id, rev) -> "$id.$rev" }
        existing(what)?.let { return it }
        val covers = albums.mapNotNull { (id, rev) ->
            try {
                get(id, rev)
            } catch (_: FileNotFoundException) {
                null
            }
        }
        val pictures = covers.mapNotNull(Tiles::read)
        if (pictures.size < 4) return covers.firstOrNull() ?: throw FileNotFoundException("no cover")
        return stored(what) { _, part -> part.outputStream().use { Tiles.collage(pictures, it) } }
    }

    /** A picture the app draws itself. */
    fun drawn(what: String, draw: (java.io.OutputStream) -> Unit): File =
        stored(what) { _, part -> part.outputStream().use(draw) }

    private fun existing(what: String): File? {
        val file = File(dir, name(origin() ?: return null, what))
        if (!file.isFile) return null
        file.setLastModified(System.currentTimeMillis())
        return file
    }

    private fun stored(what: String, make: (server: String, part: File) -> Unit): File {
        existing(what)?.let { return it }
        val server = origin() ?: throw FileNotFoundException("no server")
        val file = File(dir, name(server, what))
        dir.mkdirs()
        // Written elsewhere and renamed, so that readers never see half a file.
        val part = File.createTempFile("part", null, dir)
        try {
            make(server, part)
            if (!part.renameTo(file)) throw FileNotFoundException("cannot store picture")
        } catch (e: IOException) {
            throw FileNotFoundException(e.message)
        } finally {
            part.delete()
        }
        trim(file)
        return file
    }

    private fun fetch(url: String, part: File) {
        val connection = http.open(url)
        try {
            if (connection.responseCode != 200) throw FileNotFoundException("no picture")
            connection.inputStream.use { input -> part.outputStream().use { copy(input, it) } }
        } finally {
            connection.disconnect()
        }
    }

    private fun copy(input: InputStream, out: java.io.OutputStream) {
        val buffer = ByteArray(16 * 1024)
        var total = 0L
        while (true) {
            val n = input.read(buffer)
            if (n < 0) return
            total += n
            if (total > MAX_COVER) throw IOException("cover too large")
            out.write(buffer, 0, n)
        }
    }

    @Synchronized
    private fun trim(keep: File) {
        val files = dir.listFiles() ?: return
        var size = files.sumOf { it.length() }
        for (f in files.sortedBy { it.lastModified() }) {
            if (size <= limit) return
            if (f == keep || f.name.startsWith("part")) continue
            val length = f.length()
            if (f.delete()) size -= length
        }
    }

    private companion object {
        const val MAX_COVER = 10L * 1024 * 1024
    }
}
