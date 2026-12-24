package io.github.jeansy91.fjolka.cache

import android.os.Handler
import androidx.media3.common.Player
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.downloads.CollectionKey
import io.github.jeansy91.fjolka.downloads.Collections
import io.github.jeansy91.fjolka.downloads.FileFetch
import io.github.jeansy91.fjolka.downloads.Sync
import io.github.jeansy91.fjolka.net.Api
import io.github.jeansy91.fjolka.net.ApiException
import io.github.jeansy91.fjolka.player.PlayerController
import io.github.jeansy91.fjolka.player.StreamSource
import java.io.IOException
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Fills the [SongCache] before songs are needed: the next ones of the queue
 * while music plays, and in a job the lists listened to lately.
 */
class Prefetcher(
    private val controller: PlayerController,
    private val cache: SongCache,
    private val prefs: Prefs,
    private val fetch: FileFetch,
    private val api: Api,
    private val collections: Collections,
    /** The songs that are downloaded. Any thread. */
    private val downloaded: () -> Set<Long>,
    private val offline: () -> Boolean,
    private val metered: () -> Boolean,
    /** A download run is under way. */
    private val busy: () -> Boolean,
    private val main: Handler,
) : Player.Listener {
    private class Item(val key: String, val url: String, val durationMs: Long)

    private enum class Loaded { STORED, HALTED, REFUSED, NO_ROOM, NETWORK }

    private class NoRoom : IOException("no room")

    private val worker = Executors.newSingleThreadExecutor()
    private val listing = AtomicBoolean()

    // The next songs of the queue that aren't downloaded.
    @Volatile
    private var plan = emptyList<Item>()
    @Volatile
    private var playing = false
    private val refused = ConcurrentHashMap.newKeySet<String>()
    // Main thread only.
    private var running = false
    // The entry during which loading failed: no new try until another one plays.
    private var stalled: Long? = null
    private val updateLater = Runnable { update() }
    private val cacheChanged: () -> Unit = { changed() }

    init {
        controller.player.addListener(this)
        cache.listeners.add(cacheChanged)
    }

    override fun onEvents(player: Player, events: Player.Events) = changed()

    /** Something that matters may have changed. Any thread. */
    fun changed() {
        main.removeCallbacks(updateLater)
        main.post(updateLater)
    }

    /** The network or a setting changed: what failed is worth another try. */
    fun retry() {
        main.post {
            stalled = null
            refused.clear()
            update()
        }
    }

    private fun allowed() = cache.limit > 0 && prefs.origin != null && prefs.userId != 0L && !prefs.offlineMode && !offline()

    private fun mayLoad() = allowed() && (prefs.cacheMobile || !metered())

    private fun update() {
        val player = controller.player
        val current = controller.current
        val state = player.playbackState
        playing = player.playWhenReady
        if (current == null || state == Player.STATE_IDLE || state == Player.STATE_ENDED || !mayLoad()) {
            plan = emptyList()
            return
        }
        val next = controller.entries.drop(controller.currentIndex + 1).take(AHEAD)
            .map { controller.build(it.key, it.track, it.forced) }
            .filter { !it.local }
            .mapNotNull { e -> e.cacheKey?.let { Item(it, e.url, e.track.durationMs) } }
        plan = next
        cache.want(queue = next.map { it.key })
        if (running || !playing || stalled == current.key || next.none(::missing)) return
        // The player's own loading comes first, unless it only reads what is here.
        val here = listOfNotNull(current, controller.entries.getOrNull(controller.currentIndex + 1))
            .all { it.local || it.cacheKey?.let(cache::has) == true }
        if (player.isLoading && !here) return
        running = true
        val entry = current.key
        worker.execute {
            val failed = run()
            main.post {
                running = false
                if (failed) stalled = entry
                update()
            }
        }
    }

    private fun missing(item: Item) = item.key !in refused && !cache.has(item.key) && !cache.writing(item.key)

    // True if it has to wait for something to change.
    private fun run(): Boolean {
        while (playing && mayLoad()) {
            val item = plan.firstOrNull(::missing) ?: break
            val halted = { !mayLoad() || plan.none { it.key == item.key } }
            when (load(item, Long.MAX_VALUE, halted)) {
                Loaded.STORED, Loaded.HALTED -> Unit
                Loaded.REFUSED -> refused.add(item.key)
                Loaded.NO_ROOM, Loaded.NETWORK -> return true
            }
        }
        return false
    }

    // `max`: the largest size wanted.
    private fun load(item: Item, max: Long, halted: () -> Boolean): Loaded {
        val writer = cache.begin(item.key)
            // Someone else has it, or nothing can be written.
            ?: return if (cache.has(item.key) || cache.writing(item.key)) Loaded.HALTED else Loaded.NO_ROOM
        val cap = minOf(max, cache.limit)
        try {
            fetch.load(
                item.url, writer.part, item.durationMs,
                halted = { halted() || writer.stale || writer.part.length() > cap },
            ) { _, total ->
                if (total > 0 && (total > cap || !cache.fits(item.key, total))) throw NoRoom()
            }
            if (writer.part.length() > cap) return Loaded.NO_ROOM
            if (writer.stale) return Loaded.HALTED
            return if (cache.commit(writer)) Loaded.STORED else Loaded.NO_ROOM
        } catch (_: FileFetch.Stopped) {
            return if (writer.part.length() > cap) Loaded.NO_ROOM else Loaded.HALTED
        } catch (_: FileFetch.NoSpace) {
            return Loaded.NO_ROOM
        } catch (_: NoRoom) {
            return Loaded.NO_ROOM
        } catch (_: ApiException) {
            return Loaded.REFUSED
        } catch (_: IOException) {
            return Loaded.NETWORK
        } finally {
            // Nothing to do after a commit.
            cache.abort(writer)
        }
    }

    // The lists, for the job. Blocking.

    private fun listsAllowed() = allowed() && prefs.cachePlaylists && !metered()

    /**
     * Loads the collections listened to lately, until they fill half of the
     * cache. True if the job should be planned again.
     */
    fun lists(stop: () -> Boolean): Boolean {
        if (!listsAllowed()) return false
        if (busy() || !listing.compareAndSet(false, true)) return true
        try {
            val items = listItems(stop)
            cache.want(lists = items.map { it.key })
            val half = cache.limit / 2
            val kept = mutableListOf<String>()
            var used = 0L
            for (item in items) {
                val halted = { stop() || !listsAllowed() || busy() }
                if (halted()) return true
                if (cache.has(item.key)) {
                    if (used + cache.size(item.key) > half) break
                } else if (!cache.writing(item.key)) {
                    when (load(item, half - used, halted)) {
                        Loaded.STORED -> Unit
                        Loaded.REFUSED -> continue
                        Loaded.NO_ROOM -> break
                        Loaded.HALTED, Loaded.NETWORK -> return true
                    }
                }
                used += cache.size(item.key)
                kept.add(item.key)
            }
            cache.want(lists = kept)
            return false
        } catch (e: ApiException) {
            return e.status != 401
        } catch (_: IOException) {
            return true
        } catch (_: org.json.JSONException) {
            return false
        } finally {
            listing.set(false)
        }
    }

    private fun listItems(stop: () -> Boolean): List<Item> {
        val origin = prefs.origin ?: return emptyList()
        val plays = api.get("/api/plays?limit=200").getJSONArray("items")
        val recent = (0 until plays.length()).asSequence()
            .mapNotNull { collectionOf(plays.getJSONObject(it).optString("context")) }
            .distinct().take(COLLECTIONS).toList()
        // Without it a mix could be yesterday's.
        val mixes = recent.any { it.kind == "mix" } && collections.renewMixes() == Sync.Result.OK
        val tracks = mutableListOf<Track>()
        for (key in recent) {
            if (stop()) break
            if (key.kind == "mix" && !mixes) continue
            try {
                tracks += collections.fetch(key).tracks.take(SONGS)
            } catch (e: ApiException) {
                // Gone, or not this listener's any more.
                if (e.status == 401) throw e
            } catch (_: IllegalArgumentException) {
                // Not understood: without it.
            }
        }
        val have = downloaded()
        val server = prefs.serverKey.orEmpty()
        val transcode = prefs.transcode
        return tracks.distinctBy { it.id }
            .filter { it.id !in have && (transcode || StreamSource.playable(it.format)) }
            .map {
                val url = StreamSource.of(origin, it, prefs.quality, transcode).url
                Item(SongCache.key(server, it, url), url, it.durationMs)
            }
    }

    private fun collectionOf(context: String): CollectionKey? {
        if (context == "liked") return CollectionKey("liked", 0)
        val kind = context.substringBefore(':')
        val id = context.substringAfter(':', "").toLongOrNull() ?: return null
        return CollectionKey(kind, id).takeIf { kind in KINDS && id > 0 }
    }

    /** For tests: wait for what is being loaded. */
    fun drain() {
        worker.submit {}.get()
    }

    fun close() {
        cache.listeners.remove(cacheChanged)
        main.removeCallbacks(updateLater)
        plan = emptyList()
        playing = false
        worker.shutdownNow()
        worker.awaitTermination(5, TimeUnit.SECONDS)
    }

    private companion object {
        const val AHEAD = 10
        const val COLLECTIONS = 8
        const val SONGS = 100
        val KINDS = setOf("playlist", "mix", "theme", "album")
    }
}
