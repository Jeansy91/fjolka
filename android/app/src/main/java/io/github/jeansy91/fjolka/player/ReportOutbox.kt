package io.github.jeansy91.fjolka.player

import androidx.core.util.AtomicFile
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.net.Api
import io.github.jeansy91.fjolka.net.ApiException
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.util.concurrent.Executors

/**
 * Play reports on their way to the server. They are kept in a file until the
 * server has them, so that plays heard offline aren't lost. A report is only
 * sent to the server and by the user it was made with.
 */
class ReportOutbox(private val file: File, private val prefs: Prefs, private val api: Api) {
    // One thread: it owns the file and sends in order.
    private val worker = Executors.newSingleThreadExecutor()

    fun add(report: JSONObject) {
        val origin = prefs.origin ?: return
        val item = JSONObject().put("origin", origin).put("userId", prefs.userId).put("body", report)
        worker.execute {
            val all = read()
            all.add(item)
            write(all.takeLast(LIMIT))
            send()
        }
    }

    /** Try again, e.g. once the network is back. */
    fun flush() = worker.execute { send() }

    fun clear() = worker.execute { file.delete() }

    /** The reports of this person that wait, oldest first. */
    fun pending(): List<JSONObject> = peek()
        .filter { it.optString("origin") == prefs.origin && it.optLong("userId") == prefs.userId }
        .mapNotNull { it.optJSONObject("body") }

    /** For tests: wait until what was asked for is done. */
    fun drain() {
        worker.submit {}.get()
    }

    private fun send() {
        val all = read()
        var changed = false
        val items = all.iterator()
        while (items.hasNext()) {
            val item = items.next()
            if (item.optString("origin") != prefs.origin || item.optLong("userId") != prefs.userId) continue
            val gone = try {
                api.send("POST", "/api/plays", item.getJSONObject("body"))
                true
            } catch (e: ApiException) {
                // A report the server refuses won't be taken later either.
                if (e.status !in 400..499 || e.status in listOf(401, 403, 408, 429)) break
                true
            } catch (_: IOException) {
                break
            }
            if (gone) {
                items.remove()
                changed = true
            }
        }
        if (changed) write(all)
    }

    // Without AtomicFile: reading with it would disturb a write on the other thread.
    private fun peek(): List<JSONObject> = try {
        val array = JSONArray(file.readText())
        List(array.length()) { array.getJSONObject(it) }
    } catch (_: Exception) {
        emptyList()
    }

    private fun read(): MutableList<JSONObject> = try {
        val array = JSONArray(AtomicFile(file).readFully().decodeToString())
        MutableList(array.length()) { array.getJSONObject(it) }
    } catch (_: Exception) {
        mutableListOf()
    }

    private fun write(items: List<JSONObject>) {
        val atomic = AtomicFile(file)
        var out: java.io.FileOutputStream? = null
        try {
            out = atomic.startWrite()
            out.write(JSONArray(items).toString().toByteArray())
            atomic.finishWrite(out)
        } catch (_: IOException) {
            atomic.failWrite(out)
        }
    }

    private companion object {
        const val LIMIT = 500
    }
}
