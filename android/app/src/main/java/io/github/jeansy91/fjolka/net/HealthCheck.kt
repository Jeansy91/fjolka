package io.github.jeansy91.fjolka.net

import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL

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

    private const val PATH = "/api/health"
}
