@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka.player

import android.net.Uri
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.FileDataSource
import androidx.media3.datasource.TransferListener

/** file: URIs are downloaded songs; everything else comes from the server. */
class LocalOrOriginDataSource(private val local: DataSource, private val remote: DataSource) : DataSource {
    class Factory(private val remote: DataSource.Factory) : DataSource.Factory {
        override fun createDataSource(): DataSource =
            LocalOrOriginDataSource(FileDataSource(), remote.createDataSource())
    }

    private var open: DataSource? = null

    override fun addTransferListener(transferListener: TransferListener) {
        local.addTransferListener(transferListener)
        remote.addTransferListener(transferListener)
    }

    override fun open(dataSpec: DataSpec): Long {
        val source = if (dataSpec.uri.scheme == "file") local else remote
        open = source
        return source.open(dataSpec)
    }

    override fun read(buffer: ByteArray, offset: Int, length: Int): Int = open!!.read(buffer, offset, length)

    override fun getUri(): Uri? = open?.uri

    override fun getResponseHeaders(): Map<String, List<String>> = open?.responseHeaders.orEmpty()

    override fun close() {
        try {
            open?.close()
        } finally {
            open = null
        }
    }
}
