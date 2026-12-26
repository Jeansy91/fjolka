package io.github.jeansy91.fjolka.downloads

import io.github.jeansy91.fjolka.net.ApiException
import io.github.jeansy91.fjolka.net.ServerHttp
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection

/** Loads one song's stream into a file: all of it, or an exception. Blocking. */
class FileFetch(
    private val http: ServerHttp,
    private val check: AudioCheck,
    private val free: () -> Long,
    /** Left free on the phone. */
    private val reserve: Long = Downloader.MIN_FREE,
    /** Asked to free space before giving up for want of it. */
    private val makeRoom: (Long) -> Unit = {},
) {
    class Stopped : IOException("stopped")
    class NoSpace : IOException("no space")
    /** The server asks to come back in `seconds`. */
    class Busy(val seconds: Int) : IOException("busy")

    /**
     * `headers` may ask for the rest of `part` with a range. `accepted` is told
     * before the first byte is written; `total` is the length, -1 if unknown.
     * `part` is left for another try unless it is of no use. `wrote` is told how
     * many bytes were received and written.
     */
    fun load(
        url: String,
        part: File,
        durationMs: Long,
        halted: () -> Boolean,
        headers: Map<String, String> = mapOf("Accept-Encoding" to "identity"),
        discard: () -> Unit = { part.delete() },
        wrote: (Int) -> Unit = {},
        accepted: (HttpURLConnection, total: Long) -> Unit = { _, _ -> },
    ) {
        need()
        val resume = "Range" in headers
        val have = if (resume) part.length() else 0
        val connection = http.open(url, headers = headers)
        try {
            val status = connection.responseCode
            var total = connection.contentLengthLong
            if (status == 206) {
                val range = RANGE.matchEntire(connection.getHeaderField("Content-Range").orEmpty())
                if (!resume || range?.groupValues?.get(1)?.toLongOrNull() != have) {
                    discard()
                    throw IOException("unexpected range")
                }
                total = range.groupValues[2].toLong()
            } else if (status == 416) {
                discard()
                throw IOException("range refused")
            } else if (status != 200) {
                val after = connection.getHeaderField("Retry-After")
                if (status == 503 && after != null) throw Busy(after.trim().toIntOrNull()?.coerceIn(1, 30) ?: 2)
                throw ApiException(status)
            }
            val type = connection.contentType.orEmpty()
            // A login page of a hotel's network, for one.
            if (type.startsWith("text/") || type.startsWith("application/json")) throw IOException("not audio")
            val append = status == 206
            if (total > 0) need(total - if (append) have else 0)
            accepted(connection, total)
            connection.inputStream.use { input -> FileOutputStream(part, append).use { copy(input, it, halted, wrote) } }
            val length = part.length()
            if (total >= 0 && length != total) {
                if (length > total) discard()
                throw IOException("incomplete")
            }
            // Without a length only the audio itself tells whether it is all there.
            if (total < 0) {
                val duration = check.durationMs(part)
                if (duration == null || duration < durationMs * 0.9) {
                    discard()
                    throw IOException("incomplete")
                }
            }
            if (length == 0L) throw IOException("empty")
        } finally {
            connection.disconnect()
        }
    }

    /** Throws [NoSpace] unless `bytes` fit above the reserve. */
    fun need(bytes: Long = 0) {
        val wanted = reserve + bytes
        if (free() >= wanted) return
        makeRoom(wanted)
        if (free() < wanted) throw NoSpace()
    }

    private fun copy(input: InputStream, out: FileOutputStream, halted: () -> Boolean, wrote: (Int) -> Unit) {
        val buffer = ByteArray(64 * 1024)
        var since = 0L
        while (true) {
            if (halted()) throw Stopped()
            val n = input.read(buffer)
            if (n < 0) break
            out.write(buffer, 0, n)
            wrote(n)
            since += n
            if (since > CHECK_SPACE_EVERY) {
                since = 0
                need()
            }
        }
        out.fd.sync()
    }

    private companion object {
        const val CHECK_SPACE_EVERY = 4L * 1024 * 1024
        val RANGE = Regex("bytes (\\d+)-\\d+/(\\d+)")
    }
}
