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
        permanent(albumId, rev) ?: origin()?.let { File(dir, name(it, albumId, rev)) }?.takeIf { it.isFile }

    private fun name(server: String, albumId: Long, rev: Long) = "${Integer.toHexString(server.hashCode())}-$albumId-$rev"

    fun get(albumId: Long, rev: Long): File {
        permanent(albumId, rev)?.let { return it }
        val server = origin() ?: throw FileNotFoundException("no server")
        // Album IDs of different servers mean different albums.
        val file = File(dir, name(server, albumId, rev))
        if (file.isFile) {
            file.setLastModified(System.currentTimeMillis())
            return file
        }
        dir.mkdirs()
        // Written elsewhere and renamed, so that readers never see half a file.
        val part = File.createTempFile("part", null, dir)
        try {
            val connection = http.open("$server/api/albums/$albumId/cover?size=512&v=$rev")
            try {
                if (connection.responseCode != 200) throw FileNotFoundException("no cover")
                connection.inputStream.use { input -> part.outputStream().use { copy(input, it) } }
            } finally {
                connection.disconnect()
            }
            if (!part.renameTo(file)) throw FileNotFoundException("cannot store cover")
        } catch (e: IOException) {
            throw FileNotFoundException(e.message)
        } finally {
            part.delete()
        }
        trim(file)
        return file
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
