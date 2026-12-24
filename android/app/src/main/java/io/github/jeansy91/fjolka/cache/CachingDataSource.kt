@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka.cache

import android.net.Uri
import androidx.media3.common.C
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.FileDataSource
import androidx.media3.datasource.TransferListener
import java.io.FileOutputStream
import java.io.IOException

/**
 * Serves a stream from the [SongCache] if it is there; otherwise streams it and
 * keeps a copy if all of it is read. The spec's key names the stream. A failing
 * disk never disturbs playing.
 */
class CachingDataSource(
    private val cache: SongCache,
    private val file: DataSource,
    private val remote: DataSource,
) : DataSource {
    class Factory(private val remote: DataSource.Factory, private val cache: SongCache) : DataSource.Factory {
        override fun createDataSource(): DataSource =
            CachingDataSource(cache, FileDataSource(), remote.createDataSource())
    }

    private var active: DataSource? = null
    private var uri: Uri? = null
    private var held: String? = null
    private var writer: SongCache.Writer? = null
    private var out: FileOutputStream? = null
    private var expected = C.LENGTH_UNSET.toLong()
    private var written = 0L
    private var checkedAt = 0L

    override fun addTransferListener(transferListener: TransferListener) {
        file.addTransferListener(transferListener)
        remote.addTransferListener(transferListener)
    }

    override fun open(dataSpec: DataSpec): Long {
        uri = null
        val key = dataSpec.key
        if (key != null) {
            val cached = cache.open(key)
            if (cached != null) {
                held = key
                try {
                    active = file
                    val length = file.open(dataSpec.buildUpon().setUri(Uri.fromFile(cached)).build())
                    uri = dataSpec.uri
                    return length
                } catch (e: IOException) {
                    // Gone meanwhile: the stream. Anything else is the player's to judge.
                    if (cached.isFile) throw e
                    close()
                }
            }
        }
        active = remote
        val length = remote.open(dataSpec)
        if (key != null && dataSpec.position == 0L && dataSpec.length == C.LENGTH_UNSET.toLong() && isAudio()) {
            expected = length
            written = 0
            checkedAt = 0
            writer = cache.begin(key)
            writer?.let {
                try {
                    out = FileOutputStream(it.part)
                } catch (_: IOException) {
                    drop()
                }
            }
        }
        return length
    }

    // A login page of a hotel's network, for one.
    private fun isAudio(): Boolean {
        val type = remote.responseHeaders.entries.firstOrNull { it.key.equals("Content-Type", true) }
            ?.value?.firstOrNull().orEmpty()
        return !type.startsWith("text/") && !type.startsWith("application/json")
    }

    override fun read(buffer: ByteArray, offset: Int, length: Int): Int {
        val read = try {
            active!!.read(buffer, offset, length)
        } catch (e: IOException) {
            drop()
            throw e
        }
        if (writer != null) copy(buffer, offset, read)
        return read
    }

    private fun copy(buffer: ByteArray, offset: Int, read: Int) {
        if (read == C.RESULT_END_OF_INPUT) {
            if (expected < 0 || written == expected) done() else drop()
            return
        }
        try {
            out!!.write(buffer, offset, read)
        } catch (_: IOException) {
            return drop()
        }
        written += read
        if (written - checkedAt > CHECK_EVERY) {
            checkedAt = written
            if (written > cache.limit || cache.full()) return drop()
        }
        // The player need not ask for the end of a stream of known length.
        if (expected >= 0 && written >= expected) done()
    }

    private fun done() {
        val complete = writer ?: return
        try {
            out?.close()
        } catch (_: IOException) {
            return drop()
        }
        out = null
        writer = null
        cache.finish(complete, verify = expected < 0)
    }

    private fun drop() {
        try {
            out?.close()
        } catch (_: IOException) {
            // It goes anyway.
        }
        out = null
        writer?.let(cache::abort)
        writer = null
    }

    override fun getUri(): Uri? = uri ?: active?.uri

    override fun getResponseHeaders(): Map<String, List<String>> = active?.responseHeaders.orEmpty()

    override fun close() {
        drop()
        uri = null
        try {
            active?.close()
        } finally {
            active = null
            held?.let(cache::release)
            held = null
        }
    }

    private companion object {
        const val CHECK_EVERY = 1024L * 1024
    }
}
