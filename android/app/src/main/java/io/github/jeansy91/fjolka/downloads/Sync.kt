package io.github.jeansy91.fjolka.downloads

import android.content.Context
import io.github.jeansy91.fjolka.R
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.net.Api
import io.github.jeansy91.fjolka.net.ApiException
import org.json.JSONArray
import org.json.JSONObject
import java.io.IOException
import java.util.Locale

/**
 * Compares collections with the server. Whatever goes wrong, nothing is
 * deleted: only a well-formed answer changes what is kept. Blocking.
 */
class Sync(
    private val context: Context,
    private val api: Api,
    private val store: DownloadStore,
    private val prefs: Prefs,
) {
    enum class Result { OK, UNAUTHORIZED, FAILED }

    private class Found(val title: String, val subtitle: String, val tracks: List<Track>, val detail: JSONObject)

    /** One run of comparisons. */
    inner class Run {
        private var mixes: Result? = null

        fun collection(owner: Long, key: CollectionKey): Result {
            if (key.kind == "mix") {
                val renewed = mixes ?: renewMixes().also { mixes = it }
                // Without it the mix could be yesterday's: leave it alone.
                if (renewed != Result.OK) return renewed
            }
            return compare(owner, key)
        }
    }

    // Only the list makes the mixes of a new day; a single mix doesn't.
    private fun renewMixes(): Result = try {
        api.get("/api/mixes").getJSONArray("items")
        Result.OK
    } catch (e: ApiException) {
        if (e.status == 401) Result.UNAUTHORIZED else Result.FAILED
    } catch (_: IOException) {
        Result.FAILED
    } catch (_: org.json.JSONException) {
        Result.FAILED
    }

    private fun compare(owner: Long, key: CollectionKey): Result {
        val origin = prefs.origin ?: return Result.FAILED
        val found = try {
            fetch(key)
        } catch (e: ApiException) {
            return when (e.status) {
                401 -> Result.UNAUTHORIZED
                404 -> {
                    store.setGone(owner, key)
                    Result.OK
                }
                else -> Result.FAILED
            }
        } catch (_: IOException) {
            return Result.FAILED
        } catch (_: org.json.JSONException) {
            return Result.FAILED
        } catch (_: IllegalArgumentException) {
            return Result.FAILED
        }
        // The server changed while it answered.
        if (prefs.origin != origin) return Result.FAILED
        store.apply(owner, key, found.title, found.subtitle, found.tracks, found.detail)
        return Result.OK
    }

    /** The history, for offline; kept as it was if the server doesn't tell. */
    fun history(owner: Long) {
        try {
            val answer = api.get("/api/plays?limit=200")
            answer.getJSONArray("items")
            store.setHistory(owner, answer)
        } catch (_: IOException) {
            // Next time.
        } catch (_: org.json.JSONException) {
            // No history then.
        }
    }

    private fun fetch(key: CollectionKey): Found {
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
