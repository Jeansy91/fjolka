package io.github.jeansy91.fjolka.offline

import androidx.core.util.AtomicFile
import io.github.jeansy91.fjolka.data.Prefs
import org.json.JSONObject
import java.io.File
import java.io.IOException

/**
 * The server's last answer to "who is signed in". Only it lets the app pretend
 * to be the server, and only for that server and person.
 */
class StatusStore(private val file: File, private val prefs: Prefs) {
    @Synchronized
    fun save(origin: String, status: JSONObject) {
        file.parentFile?.mkdirs()
        val atomic = AtomicFile(file)
        var out: java.io.FileOutputStream? = null
        try {
            out = atomic.startWrite()
            out.write(JSONObject().put("origin", origin).put("status", status).toString().toByteArray())
            atomic.finishWrite(out)
        } catch (_: IOException) {
            atomic.failWrite(out)
        }
    }

    /** Null unless it is of the configured server and the person the app knows. */
    @Synchronized
    fun current(): JSONObject? = try {
        val stored = JSONObject(AtomicFile(file).readFully().decodeToString())
        stored.getJSONObject("status").takeIf {
            stored.getString("origin") == prefs.origin && prefs.userId != 0L &&
                it.getJSONObject("user").getLong("id") == prefs.userId
        }
    } catch (_: Exception) {
        null
    }

    @Synchronized
    fun delete() = AtomicFile(file).delete()
}
