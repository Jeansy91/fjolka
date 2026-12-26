package io.github.jeansy91.fjolka.update

import io.github.jeansy91.fjolka.net.ServerHttp
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.security.MessageDigest

/** The newer version that is known and, once fetched, its file. Not for the main thread. */
class UpdateStore(private val dir: File) {
    val apk = File(dir, "update.apk")
    private val part = File(dir, "update.apk.part")
    private val info = File(dir, "update.json")

    /** The release last noted for this server. */
    fun release(origin: String): Release? = try {
        val json = JSONObject(info.readText())
        if (json.optString("origin") == origin) Release.from(json) else null
    } catch (_: Exception) {
        null
    }

    fun note(origin: String, release: Release) {
        if (release(origin)?.sha256 != release.sha256) clear()
        dir.mkdirs()
        info.writeText(release.json().put("origin", origin).toString())
    }

    fun clear() {
        apk.delete()
        part.delete()
        info.delete()
    }

    /** Whether the whole file is there; its content is checked by [verify]. */
    fun downloaded(release: Release): Boolean = apk.length() == release.size

    fun verify(release: Release): Boolean = downloaded(release) && sha256(apk) == release.sha256

    /**
     * Fetches the file and checks it; nothing is left of a failed attempt.
     * `progress` hears how many bytes are there.
     */
    fun download(http: ServerHttp, url: String, release: Release, progress: (Long) -> Unit) {
        dir.mkdirs()
        apk.delete()
        try {
            val connection = http.open(url)
            try {
                if (connection.responseCode != 200) throw IOException("HTTP ${connection.responseCode}")
                connection.inputStream.use { input ->
                    part.outputStream().use { out ->
                        val buffer = ByteArray(64 * 1024)
                        var total = 0L
                        while (true) {
                            val read = input.read(buffer)
                            if (read < 0) break
                            total += read
                            // Never more than was announced, which is capped.
                            if (total > release.size) throw IOException("larger than announced")
                            out.write(buffer, 0, read)
                            progress(total)
                        }
                    }
                }
            } finally {
                connection.disconnect()
            }
            if (part.length() != release.size) throw IOException("cut off")
            if (sha256(part) != release.sha256) throw IOException("wrong checksum")
            if (!part.renameTo(apk)) throw IOException("could not keep the file")
        } finally {
            part.delete()
        }
    }

    private fun sha256(file: File): String {
        val digest = MessageDigest.getInstance("SHA-256")
        file.inputStream().use { input ->
            val buffer = ByteArray(64 * 1024)
            while (true) {
                val read = input.read(buffer)
                if (read < 0) break
                digest.update(buffer, 0, read)
            }
        }
        return digest.digest().joinToString("") { "%02x".format(it) }
    }
}
