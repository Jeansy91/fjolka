package io.github.jeansy91.fjolka.cast

import org.json.JSONArray
import org.json.JSONObject
import java.net.Inet4Address
import java.net.InetAddress

/** A Chromecast found on the phone's network. */
data class CastDevice(val id: String, val name: String, val model: String, val kind: String, val host: String)

/*
 * What an mDNS answer says, read like the server reads it (internal/cast/mdns.go),
 * so that the page can tell that both mean the same device. Anybody on the
 * network can send such an answer.
 */

/** The port the server's "add device" speaks to; speaker groups use others. */
private const val CAST_PORT = 8009
private const val MAX_DEVICES = 32
private const val MAX_ID = 64
private const val MAX_NAME = 100

private const val CAP_VIDEO = 1L
private const val CAP_GROUP = 32L

/** Null if the server couldn't be given this one. */
fun castDevice(
    serviceName: String,
    attributes: Map<String, ByteArray?>,
    addresses: List<InetAddress>,
    port: Int,
): CastDevice? {
    if (port != CAST_PORT) return null
    // The server only takes private addresses, and IPv4 is what home networks route.
    val host = addresses.firstOrNull { it is Inet4Address && it.isSiteLocalAddress }?.hostAddress ?: return null
    val txt = attributes.entries.associate { (key, value) -> key.lowercase() to value?.toString(Charsets.UTF_8).orEmpty() }
    val id = deviceId(txt["id"].orEmpty()).ifEmpty { deviceId(serviceName) }
    if (id.isEmpty()) return null
    val name = cleanName(txt["fn"].orEmpty()).ifEmpty { cleanName(serviceName) }
    return CastDevice(id, name, cleanName(txt["md"].orEmpty()), kindOf(txt["ca"].orEmpty()), host)
}

/** Letters and digits in lower case, without "-"; empty for anything else. */
internal fun deviceId(text: String): String {
    val id = text.replace("-", "").lowercase()
    return if (id.length <= MAX_ID && id.all { it in 'a'..'z' || it in '0'..'9' }) id else ""
}

internal fun kindOf(capabilities: String): String {
    val bits = capabilities.toLongOrNull() ?: return "video"
    return when {
        bits and CAP_GROUP != 0L -> "group"
        bits and CAP_VIDEO != 0L -> "video"
        else -> "audio"
    }
}

/** Without control and formatting characters, and not endless. */
internal fun cleanName(text: String): String {
    val clean = StringBuilder()
    text.codePoints().forEach {
        when (Character.getType(it).toByte()) {
            Character.CONTROL, Character.FORMAT, Character.LINE_SEPARATOR, Character.PARAGRAPH_SEPARATOR,
            Character.SURROGATE,
            -> Unit
            else -> clean.appendCodePoint(it)
        }
    }
    val trimmed = clean.toString().trim()
    if (trimmed.codePointCount(0, trimmed.length) <= MAX_NAME) return trimmed
    return trimmed.substring(0, trimmed.offsetByCodePoints(0, MAX_NAME))
}

/** The devices of one search, each once, in the order they were found. */
class CastFinds {
    private val byId = LinkedHashMap<String, CastDevice>()

    /** Whether the list changed. */
    fun add(device: CastDevice): Boolean {
        if (device.id in byId || byId.size >= MAX_DEVICES) return false
        byId[device.id] = device
        return true
    }

    /** The message `castDevices` for the page. */
    fun message(done: Boolean): JSONObject {
        val devices = JSONArray()
        for (d in byId.values) {
            devices.put(
                JSONObject().put("id", d.id).put("name", d.name).put("model", d.model).put("kind", d.kind).put("host", d.host),
            )
        }
        return JSONObject().put("type", "castDevices").put("devices", devices).put("done", done)
    }
}
