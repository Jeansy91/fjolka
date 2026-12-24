package io.github.jeansy91.fjolka.offline

import androidx.core.net.toUri
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.net.ServerAddress

/** The server as the WebView sees it while the real one can't be reached. */
class OfflineWeb(
    private val reach: Reach,
    private val shell: WebShell,
    private val server: OfflineServer,
    private val status: StatusStore,
    private val prefs: Prefs,
) {
    /** There is a copy of the web app and someone it was signed in as. */
    fun ready(): Boolean = shell.available() && status.current() != null

    /** Null: let the request go to the network. Not for the main thread. */
    fun intercept(method: String, url: String): Answer? {
        val origin = prefs.origin ?: return null
        if (!reach.offline || !ServerAddress.sameOrigin(url, origin) || !ready()) return null
        val uri = url.toUri()
        val path = uri.encodedPath.orEmpty()
        if (path.startsWith("/api/") || path.startsWith("/rest/")) return server.handle(method, path, uri.encodedQuery)
        if (method != "GET" && method != "HEAD") return server.unavailable()
        // Only files of the copy's list; every other path is the app's router.
        val name = uri.path.orEmpty().removePrefix("/")
        val found = shell.file(name)
        val file = found ?: shell.file(WebShell.INDEX) ?: return server.unavailable()
        val type = TYPES[file.name.substringAfterLast('.').lowercase()] ?: "application/octet-stream"
        return try {
            server.answer(200, type, file.readBytes())
        } catch (_: java.io.IOException) {
            server.unavailable()
        }
    }

    private companion object {
        val TYPES = mapOf(
            "html" to "text/html; charset=utf-8",
            "js" to "text/javascript; charset=utf-8",
            "mjs" to "text/javascript; charset=utf-8",
            "css" to "text/css; charset=utf-8",
            "json" to "application/json",
            "webmanifest" to "application/manifest+json",
            "svg" to "image/svg+xml",
            "png" to "image/png",
            "jpg" to "image/jpeg",
            "webp" to "image/webp",
            "ico" to "image/x-icon",
            "woff2" to "font/woff2",
            "woff" to "font/woff",
            "txt" to "text/plain; charset=utf-8",
        )
    }
}
