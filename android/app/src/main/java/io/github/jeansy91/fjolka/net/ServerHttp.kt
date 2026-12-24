package io.github.jeansy91.fjolka.net

import android.webkit.CookieManager
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL

/** Where the session cookie comes from; the WebView's store in the app. */
fun interface CookieSource {
    fun cookie(origin: String): String?

    /** Keep a cookie the server set, given as its `Set-Cookie` header. */
    fun store(origin: String, setCookie: String) {}

    companion object {
        val WEBVIEW: CookieSource = object : CookieSource {
            override fun cookie(origin: String): String? = CookieManager.getInstance().getCookie(origin)

            override fun store(origin: String, setCookie: String) {
                CookieManager.getInstance().run {
                    setCookie(origin, setCookie)
                    flush()
                }
            }
        }
    }
}

/**
 * All requests to the server (streams, API, covers) go through here, so that
 * the session cookie can't reach anyone else: it is read per request, only for
 * URLs of the server's origin, and redirects are only followed within it.
 * Cookies are never logged.
 */
class ServerHttp(private val origin: () -> String?, var cookies: CookieSource = CookieSource.WEBVIEW) {
    fun open(
        url: String,
        method: String = "GET",
        headers: Map<String, String> = emptyMap(),
        body: ByteArray? = null,
    ): HttpURLConnection {
        val server = origin() ?: throw IOException("no server configured")
        var target = url
        repeat(MAX_REDIRECTS) {
            if (!ServerAddress.sameOrigin(target, server)) throw IOException("request to another origin refused")
            val connection = URL(target).openConnection() as HttpURLConnection
            connection.instanceFollowRedirects = false
            connection.connectTimeout = 10_000
            connection.readTimeout = 30_000
            connection.requestMethod = method
            headers.forEach { (name, value) -> connection.setRequestProperty(name, value) }
            val sent = cookies.cookie(server)
            sent?.let { connection.setRequestProperty("Cookie", it) }
            if (body != null) {
                connection.doOutput = true
                connection.setRequestProperty("Content-Type", "application/json")
                connection.outputStream.use { it.write(body) }
            }
            val status = connection.responseCode
            keepRenewed(server, sent, connection)
            if (status !in REDIRECTS) return connection
            val next = connection.getHeaderField("Location")
            connection.disconnect()
            if (next == null) throw IOException("redirect without target")
            target = URL(URL(target), next).toString()
        }
        throw IOException("too many redirects")
    }

    /**
     * The server renews the session cookie while it is used; without this,
     * somebody who only listens in the car would be signed out. Never a
     * removal, and not if the sign-in changed while the request was under way:
     * that would bring an old one back. Only reached for the server's origin.
     */
    private fun keepRenewed(server: String, sent: String?, connection: HttpURLConnection) {
        if (sent == null) return
        val renewed = connection.headerFields.entries
            .filter { (name: String?, _) -> name.equals("Set-Cookie", ignoreCase = true) }
            .flatMap { it.value }
            .filter { it.startsWith("$SESSION=") && !it.startsWith("$SESSION=;") }
        if (renewed.isEmpty() || cookies.cookie(server) != sent) return
        cookies.store(server, renewed.last())
    }

    private companion object {
        const val SESSION = "fjolka_session"
        const val MAX_REDIRECTS = 5
        val REDIRECTS = setOf(301, 302, 303, 307, 308)
    }
}
