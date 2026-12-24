@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka.player

import android.net.Uri
import androidx.media3.common.C
import androidx.media3.common.PlaybackException
import androidx.media3.datasource.BaseDataSource
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DataSourceException
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.HttpDataSource
import io.github.jeansy91.fjolka.net.ServerHttp
import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection

/**
 * Loads streams through [ServerHttp]. Media3's own HTTP source would carry the
 * cookie along a redirect to another origin.
 */
class OriginDataSource(private val http: ServerHttp) : BaseDataSource(true) {
    class Factory(private val http: ServerHttp) : DataSource.Factory {
        override fun createDataSource(): DataSource = OriginDataSource(http)
    }

    private var connection: HttpURLConnection? = null
    private var input: InputStream? = null
    private var uri: Uri? = null
    private var remaining = C.LENGTH_UNSET.toLong()
    private var opened = false
    private lateinit var spec: DataSpec

    override fun open(dataSpec: DataSpec): Long {
        spec = dataSpec
        uri = dataSpec.uri
        transferInitializing(dataSpec)
        val headers = mutableMapOf("Accept-Encoding" to "identity")
        if (dataSpec.position > 0 || dataSpec.length != C.LENGTH_UNSET.toLong()) {
            val end = if (dataSpec.length == C.LENGTH_UNSET.toLong()) "" else dataSpec.position + dataSpec.length - 1
            headers["Range"] = "bytes=${dataSpec.position}-$end"
        }
        try {
            val c = http.open(dataSpec.uri.toString(), headers = headers)
            connection = c
            val status = c.responseCode
            if (status !in 200..299) {
                val error = HttpDataSource.InvalidResponseCodeException(
                    status, c.responseMessage, null, named(c.headerFields), dataSpec, ByteArray(0),
                )
                closeConnection()
                throw error
            }
            val stream = c.inputStream
            input = stream
            var length = c.contentLengthLong
            // A server that ignores the range sends everything.
            if (status == 200 && dataSpec.position > 0) {
                skip(stream, dataSpec.position)
                if (length >= 0) length -= dataSpec.position
            }
            remaining = if (dataSpec.length != C.LENGTH_UNSET.toLong()) dataSpec.length else length
            if (remaining < 0) remaining = C.LENGTH_UNSET.toLong()
        } catch (e: HttpDataSource.HttpDataSourceException) {
            throw e
        } catch (e: IOException) {
            closeConnection()
            throw HttpDataSource.HttpDataSourceException.createForIOException(e, dataSpec, HttpDataSource.HttpDataSourceException.TYPE_OPEN)
        }
        opened = true
        transferStarted(dataSpec)
        return remaining
    }

    // Java lists the status line among the headers, under a null name.
    private fun named(headers: Map<String, List<String>>): Map<String, List<String>> = buildMap {
        for ((name: String?, values) in headers) if (name != null) put(name, values)
    }

    private fun skip(stream: InputStream, count: Long) {
        val buffer = ByteArray(8192)
        var left = count
        while (left > 0) {
            val read = stream.read(buffer, 0, minOf(left, buffer.size.toLong()).toInt())
            if (read < 0) throw DataSourceException(PlaybackException.ERROR_CODE_IO_READ_POSITION_OUT_OF_RANGE)
            left -= read
        }
    }

    override fun read(buffer: ByteArray, offset: Int, length: Int): Int {
        if (length == 0) return 0
        if (remaining == 0L) return C.RESULT_END_OF_INPUT
        val wanted = if (remaining == C.LENGTH_UNSET.toLong()) length else minOf(remaining, length.toLong()).toInt()
        val read = try {
            val n = input!!.read(buffer, offset, wanted)
            if (n < 0 && remaining != C.LENGTH_UNSET.toLong()) throw IOException("stream ended early")
            n
        } catch (e: IOException) {
            throw HttpDataSource.HttpDataSourceException.createForIOException(e, spec, HttpDataSource.HttpDataSourceException.TYPE_READ)
        }
        if (read < 0) return C.RESULT_END_OF_INPUT
        if (remaining != C.LENGTH_UNSET.toLong()) remaining -= read
        bytesTransferred(read)
        return read
    }

    override fun getUri(): Uri? = uri

    override fun getResponseHeaders(): Map<String, List<String>> =
        connection?.headerFields?.let(::named).orEmpty()

    override fun close() {
        uri = null
        closeConnection()
        if (opened) {
            opened = false
            transferEnded()
        }
    }

    private fun closeConnection() {
        try {
            input?.close()
        } catch (_: IOException) {
            // Nothing left to do with it.
        }
        input = null
        connection?.disconnect()
        connection = null
    }
}
