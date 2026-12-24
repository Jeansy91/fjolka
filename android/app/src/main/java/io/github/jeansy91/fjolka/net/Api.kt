package io.github.jeansy91.fjolka.net

import io.github.jeansy91.fjolka.data.Track
import org.json.JSONArray
import org.json.JSONObject
import java.io.IOException
import java.net.URLEncoder

/** The server answered with an error. */
class ApiException(val status: Int) : IOException("HTTP $status")

/** The parts of the server's API the app uses itself. Blocking: not for the main thread. */
class Api(private val origin: () -> String?, val http: ServerHttp) {
    fun get(path: String): JSONObject = call("GET", path, null)

    fun send(method: String, path: String, body: JSONObject? = null) {
        call(method, path, body)
    }

    private fun call(method: String, path: String, body: JSONObject?): JSONObject {
        val server = origin() ?: throw IOException("no server configured")
        val connection = http.open(
            server + path, method, mapOf("Accept" to "application/json"), body?.toString()?.toByteArray(),
        )
        try {
            val status = connection.responseCode
            if (status !in 200..299) throw ApiException(status)
            val text = connection.inputStream.use { it.readBytes() }.decodeToString()
            return if (text.isBlank()) JSONObject() else JSONObject(text)
        } finally {
            connection.disconnect()
        }
    }

    fun radio(kind: String, id: Long, range: Int, exclude: List<Long> = emptyList(), after: Long? = null): RadioBatch {
        var path = "/api/radio?seed=$kind:$id&range=$range&limit=20"
        if (exclude.isNotEmpty()) path += "&exclude=" + exclude.joinToString(",")
        if (after != null) path += "&after=$after"
        val json = get(path)
        val seed = json.optJSONObject("seed")
        val label = seed?.let { s ->
            s.optString(if (kind == "track") "title" else "name").ifEmpty { s.optString("artistName") }
        }.orEmpty()
        return RadioBatch(json.optString("context", "radio:$kind:$id"), label, tracksOf(json.optJSONArray("items"), "track"))
    }

    companion object {
        fun encode(value: String): String = URLEncoder.encode(value, "UTF-8")

        /** The tracks of a JSON array, each either the object itself or in the field `key`. */
        fun tracksOf(array: JSONArray?, key: String? = null): List<Track> {
            if (array == null) return emptyList()
            return (0 until array.length()).mapNotNull { i ->
                val item = array.optJSONObject(i)
                Track.from(if (key == null) item else item?.optJSONObject(key))
            }
        }
    }
}

data class RadioBatch(val context: String, val label: String, val tracks: List<Track>)
