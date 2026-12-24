package io.github.jeansy91.fjolka.offline

import android.net.Uri
import androidx.core.util.AtomicFile
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.net.Api
import io.github.jeansy91.fjolka.net.ServerHttp
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.security.MessageDigest

/**
 * The copy of the server's web app. A new version is loaded into a new folder
 * and only used once every file is there and right.
 */
class WebShell(
    private val dir: File,
    private val api: Api,
    private val http: ServerHttp,
    private val prefs: Prefs,
) {
    private class Copy(
        val folder: File,
        val version: String,
        val origin: String,
        val server: String,
        /** The server's Content-Security-Policy for the page. */
        val csp: String?,
        val files: Set<String>,
    )

    private val pointer get() = File(dir, "current.json")

    @Volatile
    private var copy: Copy? = load()

    private fun ours(): Copy? = copy?.takeIf { it.origin == prefs.origin || it.server == prefs.serverKey }

    fun available(): Boolean = ours() != null

    fun csp(): String? = ours()?.csp

    /** The copied file of a request path without the leading slash; null if there is none. */
    fun file(path: String): File? {
        val current = ours() ?: return null
        return if (path in current.files) File(current.folder, path) else null
    }

    /** Copies the web app if it changed. Blocking. */
    @Synchronized
    fun update() {
        val origin = prefs.origin ?: return
        try {
            val manifest = api.get("/api/app/web")
            val version = manifest.getString("version")
            val current = copy
            if (current != null && current.version == version && current.origin == origin) return
            val files = manifest.getJSONArray("files")
            require(files.length() in 1..MAX_FILES)
            val wanted = List(files.length()) { files.getJSONObject(it) }
            require(wanted.all { safe(it.getString("path")) })
            require(wanted.any { it.getString("path") == INDEX })
            require(wanted.sumOf { it.getLong("size").also { size -> require(size in 0..MAX_BYTES) } } <= MAX_BYTES)
            var number = 1
            while (File(dir, "v$number").exists()) number++
            val folder = File(dir, "v$number")
            var complete = false
            try {
                var csp: String? = null
                for (file in wanted) {
                    val path = file.getString("path")
                    val header = fetch(origin, path, File(folder, path), file.getLong("size"), file.getString("sha256"))
                    if (path == INDEX) csp = header
                }
                // The server changed while it answered.
                if (prefs.origin != origin) return
                val next = Copy(
                    folder, version, origin, prefs.serverKey ?: origin, csp,
                    wanted.mapTo(HashSet()) { it.getString("path") },
                )
                store(next)
                copy = next
                complete = true
            } finally {
                if (!complete) folder.deleteRecursively()
            }
            dir.listFiles()?.forEach { if (it.isDirectory && it != folder) it.deleteRecursively() }
        } catch (_: IOException) {
            // Next time; the old copy stays.
        } catch (_: org.json.JSONException) {
            // Likewise.
        } catch (_: IllegalArgumentException) {
            // Likewise.
        }
    }

    /** Downloads one file and checks it; returns its Content-Security-Policy. */
    private fun fetch(origin: String, path: String, target: File, size: Long, sha256: String): String? {
        // The server redirects "/index.html" to "/".
        val url = if (path == INDEX) "$origin/" else "$origin/" + path.split('/').joinToString("/") { Uri.encode(it) }
        val connection = http.open(url)
        try {
            if (connection.responseCode != 200) throw IOException("HTTP ${connection.responseCode} for a file")
            target.parentFile?.mkdirs()
            val digest = MessageDigest.getInstance("SHA-256")
            var total = 0L
            connection.inputStream.use { input ->
                target.outputStream().use { out ->
                    val buffer = ByteArray(16 * 1024)
                    while (true) {
                        val n = input.read(buffer)
                        if (n < 0) break
                        total += n
                        if (total > size) throw IOException("file too large")
                        digest.update(buffer, 0, n)
                        out.write(buffer, 0, n)
                    }
                }
            }
            if (total != size || !digest.digest().joinToString("") { "%02x".format(it) }.equals(sha256, ignoreCase = true)) {
                throw IOException("file differs")
            }
            return connection.getHeaderField("Content-Security-Policy")
        } finally {
            connection.disconnect()
        }
    }

    private fun load(): Copy? = try {
        val json = JSONObject(AtomicFile(pointer).readFully().decodeToString())
        val files = json.getJSONArray("files")
        Copy(
            File(dir, json.getString("folder")), json.getString("version"), json.getString("origin"),
            json.getString("server"), json.optString("csp").ifEmpty { null },
            (0 until files.length()).mapTo(HashSet()) { files.getString(it) },
        ).takeIf { File(it.folder, INDEX).isFile }
    } catch (_: Exception) {
        null
    }

    private fun store(next: Copy) {
        val json = JSONObject()
            .put("folder", next.folder.name)
            .put("version", next.version)
            .put("origin", next.origin)
            .put("server", next.server)
            .put("csp", next.csp.orEmpty())
            .put("files", JSONArray(next.files))
        val atomic = AtomicFile(pointer)
        val out = atomic.startWrite()
        try {
            out.write(json.toString().toByteArray())
            atomic.finishWrite(out)
        } catch (e: IOException) {
            atomic.failWrite(out)
            throw e
        }
    }

    companion object {
        const val INDEX = "index.html"
        private const val MAX_FILES = 2000
        private const val MAX_BYTES = 100L * 1024 * 1024

        /** A relative path that stays below the folder it is put into. */
        fun safe(path: String): Boolean = path.length in 1..300 && path.none { it == '\\' || it.code < 32 } &&
            path.split('/').none { it.isEmpty() || it == "." || it == ".." }
    }
}
