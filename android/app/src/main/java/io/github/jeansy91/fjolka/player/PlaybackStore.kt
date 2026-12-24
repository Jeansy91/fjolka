package io.github.jeansy91.fjolka.player

import androidx.core.util.AtomicFile
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.util.concurrent.Executors

/** Queue and position on disk, for resuming after the process was gone. */
class PlaybackStore(private val file: File) {
    private val worker = Executors.newSingleThreadExecutor()

    /** Read once at start; small enough for the main thread, which must answer the page quickly. */
    fun load(): JSONObject? = try {
        JSONObject(AtomicFile(file).readFully().decodeToString())
    } catch (_: Exception) {
        null
    }

    fun save(state: JSONObject) {
        worker.execute {
            val atomic = AtomicFile(file)
            var out: java.io.FileOutputStream? = null
            try {
                out = atomic.startWrite()
                out.write(state.toString().toByteArray())
                atomic.finishWrite(out)
            } catch (_: IOException) {
                atomic.failWrite(out)
            }
        }
    }

    fun delete() {
        worker.execute { AtomicFile(file).delete() }
    }

    /** For tests: wait until what was asked for is done. */
    fun drain() {
        worker.submit {}.get()
    }
}
