package io.github.jeansy91.fjolka.downloads

import android.content.Context
import io.github.jeansy91.fjolka.R
import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.net.Api
import io.github.jeansy91.fjolka.net.ApiException
import org.json.JSONArray
import org.json.JSONObject
import java.io.IOException
import java.util.Locale

/** The collections as the server has them. Blocking. */
class Collections(private val context: Context, private val api: Api) {
    class Found(val title: String, val subtitle: String, val tracks: List<Track>, val detail: JSONObject)

    // Only the list makes the mixes of a new day; a single mix doesn't.
    fun renewMixes(): Sync.Result = try {
        api.get("/api/mixes").getJSONArray("items")
        Sync.Result.OK
    } catch (e: ApiException) {
        if (e.status == 401) Sync.Result.UNAUTHORIZED else Sync.Result.FAILED
    } catch (_: IOException) {
        Sync.Result.FAILED
    } catch (_: org.json.JSONException) {
        Sync.Result.FAILED
    }

    /** Throws what [Api.get] does, and for answers it doesn't understand. */
    fun fetch(key: CollectionKey): Found {
        val id = key.id
        fun detail(path: String) = api.get(path).also { require(it.getLong("id") == id) }
        return when (key.kind) {
            "album" -> detail("/api/albums/$id").let {
                Found(it.getString("title"), it.getJSONObject("artist").optString("name"), tracks(it.getJSONArray("tracks")), it)
            }
            "playlist" -> detail("/api/playlists/$id").let {
                val owner = if (it.optBoolean("own", true)) "" else it.optString("owner")
                Found(it.getString("name"), owner, tracks(it.getJSONArray("tracks")), it)
            }
            "mix" -> detail("/api/mixes/$id").let {
                val title = if (it.optString("kind") == "discovery") {
                    context.getString(R.string.discovery_mix)
                } else {
                    context.getString(R.string.daily_mix, it.optInt("position"))
                }
                val artists = it.optJSONArray("artists") ?: JSONArray()
                val names = (0 until artists.length()).joinToString(", ") { i -> artists.optJSONObject(i)?.optString("name").orEmpty() }
                Found(title, names, tracks(it.getJSONArray("tracks"), "track"), it)
            }
            "theme" -> detail("/api/themes/$id?lang=$lang").let {
                Found(it.getString("name"), "", tracks(it.getJSONArray("tracks"), "track"), it)
            }
            "liked" -> liked()
            else -> throw IllegalArgumentException(key.kind)
        }
    }

    // All pages or nothing.
    private fun liked(): Found {
        val all = JSONArray()
        var cursor = ""
        var pages = 0
        do {
            require(pages++ < MAX_PAGES)
            val page = api.get("/api/likes?limit=200" + if (cursor.isEmpty()) "" else "&cursor=${Api.encode(cursor)}")
            val items = page.getJSONArray("items")
            for (i in 0 until items.length()) all.put(items.getJSONObject(i))
            cursor = page.optString("next")
        } while (cursor.isNotEmpty())
        return Found(context.getString(R.string.liked_songs), "", tracks(all), JSONObject().put("items", all))
    }

    // Every entry has to be a song: a half understood answer would delete the rest.
    private fun tracks(array: JSONArray, key: String? = null): List<Track> = List(array.length()) {
        val item = array.getJSONObject(it)
        requireNotNull(Track.from(if (key == null) item else item.getJSONObject(key)))
    }

    private val lang: String get() = if (Locale.getDefault().language == "de") "de" else "en"

    private companion object {
        const val MAX_PAGES = 500
    }
}
