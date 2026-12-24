package io.github.jeansy91.fjolka.net

import java.net.IDN
import java.net.URI

/**
 * Turns what a person types into the server's address. Only the origin is kept:
 * the session cookie, the bridge and all requests are tied to it.
 */
object ServerAddress {
    /**
     * The origins to try for an input, best first; empty if it is no usable
     * address. Without a scheme, names are tried with https first; IPs,
     * localhost and addresses with a port are home servers, where http is likely.
     */
    fun candidates(input: String): List<String> {
        var text = input.trim()
        if (text.isEmpty() || text.any { it.isWhitespace() }) return emptyList()
        if ("://" in text) return listOfNotNull(origin(text))
        // An IPv6 address typed without brackets.
        if (text.count { it == ':' } > 1 && !text.startsWith("[")) text = "[${text.trimEnd('/')}]"
        val http = origin("http://$text") ?: return emptyList()
        val https = origin("https://$text") ?: return emptyList()
        val authority = text.substringBefore('/')
        val host = URI(http).host
        val local = host == "localhost" || host.startsWith("[") || isIpv4(host) ||
            Regex(":\\d+$").containsMatchIn(authority)
        return if (local) listOf(http, https) else listOf(https, http)
    }

    /**
     * The canonical origin (lower case, no default port) of a URL that has no
     * path, query, fragment or user; null otherwise.
     */
    fun origin(url: String): String? {
        val uri = parse(url) ?: return null
        if (uri.rawPath.orEmpty() !in listOf("", "/")) return null
        if (uri.rawQuery != null || uri.rawFragment != null || uri.rawUserInfo != null) return null
        return originOf(uri)
    }

    /** Whether a URL belongs to the origin, whatever its path. */
    fun sameOrigin(url: String, origin: String): Boolean {
        val uri = parse(url) ?: return false
        return uri.rawUserInfo == null && originOf(uri) == origin
    }

    private fun parse(url: String): URI? = try {
        val trimmed = url.trim()
        val scheme = trimmed.substringBefore("://", "").lowercase()
        if (scheme != "http" && scheme != "https") {
            null
        } else {
            // International names are turned into the form the WebView uses.
            val rest = trimmed.substringAfter("://")
            val end = rest.indexOfFirst { it == '/' || it == '?' || it == '#' }.let { if (it < 0) rest.length else it }
            var authority = rest.substring(0, end)
            if (authority.any { it.code > 127 }) authority = IDN.toASCII(authority)
            URI("$scheme://$authority${rest.substring(end)}").takeIf { it.host != null && it.port <= 65535 }
        }
    } catch (_: Exception) {
        null
    }

    private fun originOf(uri: URI): String {
        val scheme = uri.scheme.lowercase()
        val default = if (scheme == "https") 443 else 80
        val port = if (uri.port == -1 || uri.port == default) "" else ":${uri.port}"
        return "$scheme://${uri.host.lowercase()}$port"
    }

    private fun isIpv4(host: String) = Regex("\\d{1,3}(\\.\\d{1,3}){3}").matches(host)
}
