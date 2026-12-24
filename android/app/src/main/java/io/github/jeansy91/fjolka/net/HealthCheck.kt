package io.github.jeansy91.fjolka.net

import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit

/** Whether a Fjolka answers at an address. No cookie is involved. */
object HealthCheck {
    /**
     * The origin to store, or null. A redirect (e.g. http to https) is followed
     * once, if it leads to the health check of the same host.
     */
    fun origin(candidate: String, redirected: Boolean = false): String? = try {
        val connection = URL("$candidate$PATH").openConnection() as HttpURLConnection
        try {
            connection.instanceFollowRedirects = false
            connection.connectTimeout = 5000
            connection.readTimeout = 5000
            when (connection.responseCode) {
                200 -> {
                    val text = connection.inputStream.use { it.readBytes() }.decodeToString()
                    candidate.takeIf { JSONObject(text).optString("status") == "ok" }
                }
                301, 302, 307, 308 -> {
                    val next = URL(URL("$candidate$PATH"), connection.getHeaderField("Location"))
                    val target = ServerAddress.origin("${next.protocol}://${next.authority}")
                    if (!redirected && target != null && next.path == PATH && next.host.equals(URL(candidate).host, true)) {
                        origin(target, redirected = true)
                    } else {
                        null
                    }
                }
                else -> null
            }
        } finally {
            connection.disconnect()
        }
    } catch (_: Exception) {
        null
    }

    /** Whether the stored server answers right now; blocking, at most about `timeoutMs`. */
    fun answers(origin: String, timeoutMs: Int): Boolean {
        val asked = askers.submit<Boolean> {
            val connection = URL("$origin$PATH").openConnection() as HttpURLConnection
            try {
                connection.instanceFollowRedirects = false
                connection.connectTimeout = timeoutMs
                connection.readTimeout = timeoutMs
                connection.responseCode == 200 &&
                    JSONObject(connection.inputStream.use { it.readBytes() }.decodeToString()).optString("status") == "ok"
            } finally {
                connection.disconnect()
            }
        }
        // Looking up a name has no timeout of its own.
        return try {
            asked.get(timeoutMs.toLong(), TimeUnit.MILLISECONDS)
        } catch (_: Exception) {
            asked.cancel(true)
            false
        }
    }

    private val askers = Executors.newCachedThreadPool()

    private const val PATH = "/api/health"
}
