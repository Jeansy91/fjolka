package io.github.jeansy91.fjolka.downloads

import android.content.Context
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.net.Api
import io.github.jeansy91.fjolka.net.ApiException
import java.io.IOException

/**
 * Compares collections with the server. Whatever goes wrong, nothing is
 * deleted: only a well-formed answer changes what is kept. Blocking.
 */
class Sync(
    context: Context,
    private val api: Api,
    private val store: DownloadStore,
    private val prefs: Prefs,
) {
    enum class Result { OK, UNAUTHORIZED, FAILED }

    private val collections = Collections(context, api)

    /** One run of comparisons. */
    inner class Run {
        private var mixes: Result? = null

        fun collection(owner: Long, key: CollectionKey): Result {
            if (key.kind == "mix") {
                val renewed = mixes ?: collections.renewMixes().also { mixes = it }
                // Without it the mix could be yesterday's: leave it alone.
                if (renewed != Result.OK) return renewed
            }
            return compare(owner, key)
        }
    }

    private fun compare(owner: Long, key: CollectionKey): Result {
        val origin = prefs.origin ?: return Result.FAILED
        val found = try {
            collections.fetch(key)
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
}
