package io.github.jeansy91.fjolka

import io.github.jeansy91.fjolka.downloads.Downloads
import mockwebserver3.MockResponse
import mockwebserver3.RecordedRequest
import org.json.JSONArray
import org.json.JSONObject

// What the tests of downloads and offline operation do with the Harness.

val Harness.downloads: Downloads get() = Fjolka.downloads(context)
val Harness.store get() = Fjolka.store(context)

/** Waits for everything the downloads have under way. */
fun Harness.settle() {
    idle()
    downloads.drain()
    idle()
}

fun Harness.signedIn(userId: Long = 1, serverId: String = "srv1") {
    answers["/api/auth/status"] =
        """{"setupRequired":false,"transcode":false,"serverId":"$serverId","user":{"id":$userId,"displayName":"Ann"}}"""
    hello(userId)
    settle()
}

fun Harness.album(id: Long = 3, vararg songs: JSONObject) {
    answers["/api/albums/$id"] = JSONObject().put("id", id).put("title", "Album")
        .put("artist", JSONObject().put("id", 7).put("name", "Artist")).put("year", 1999)
        .put("tracks", JSONArray(songs.toList())).put("moreByArtist", JSONArray()).toString()
}

fun Harness.playlist(id: Long, vararg songs: JSONObject, own: Boolean = true, name: String = "Road") {
    answers["/api/playlists/$id"] = JSONObject().put("id", id).put("name", name).put("own", own).put("blend", true)
        .put("owner", "Bo").put("songCount", songs.size).put("tracks", JSONArray(songs.toList())).toString()
}

fun song(id: Long) = Harness.track(id)

fun Harness.keep(kind: String, id: Long, on: Boolean = true) {
    say(JSONObject().put("type", "download").put("kind", kind).put("id", id).put("on", on))
    settle()
}

fun Harness.load(): Boolean {
    val again = downloads.work({ false })
    settle()
    return again
}

/** The `downloads` message as it would be now. */
fun Harness.overview(): JSONObject = downloads.message()

fun Harness.item(kind: String = "album"): JSONObject {
    val items = overview().getJSONArray("items")
    return (0 until items.length()).map(items::getJSONObject).first { it.getString("kind") == kind }
}

fun Harness.onPhone() = store.tracksOnPhone().sorted()

fun Harness.streams() = seen.filter { "/stream" in it.path }.map { it.path }

fun answer(code: Int = 200, body: String = "", vararg headers: Pair<String, String>): MockResponse =
    MockResponse.Builder().code(code).body(body).apply { headers.forEach { addHeader(it.first, it.second) } }.build()

val RecordedRequest.path: String get() = url.encodedPath
