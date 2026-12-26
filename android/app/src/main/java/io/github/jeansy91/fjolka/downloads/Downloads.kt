package io.github.jeansy91.fjolka.downloads

import android.os.Handler
import android.os.SystemClock
import io.github.jeansy91.fjolka.bridge.PageMessage
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.net.Api
import io.github.jeansy91.fjolka.net.ApiException
import io.github.jeansy91.fjolka.offline.Reach
import io.github.jeansy91.fjolka.offline.StatusStore
import io.github.jeansy91.fjolka.offline.WebShell
import io.github.jeansy91.fjolka.player.PageSink
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

/** The system's side of the downloads: JobScheduler. */
interface Jobs {
    /** Plans the download; `tapped`: the listener asked for it just now. */
    fun download(tapped: Boolean)
    fun daily()
    fun cancel()
    /** Plans filling the song cache from the lists listened to: now and once a day. */
    fun lists()
    fun cancelLists()
}

/**
 * The downloads as the rest of the app sees them: the page's messages, when to
 * compare with the server, and what to tell the page. `actions` changes what is
 * kept and never waits for the network; `net` does that.
 */
class Downloads(
    private val store: DownloadStore,
    private val sync: Sync,
    private val downloader: Downloader,
    private val reach: Reach,
    private val prefs: Prefs,
    private val status: StatusStore,
    private val shell: WebShell,
    private val api: Api,
    private val jobs: Jobs,
    private val main: Handler,
    private val free: () -> Long,
    /** What would be freed for a download if need be. */
    private val reclaimable: () -> Long,
    private val metered: () -> Boolean,
    private val visible: () -> Boolean,
    private val playing: () -> File?,
    /** Told on the main thread when the songs on the phone changed. */
    private val onSongs: () -> Unit,
    /** Back online: plays that waited can go. */
    private val onBack: () -> Unit,
    private val now: () -> Long = System::currentTimeMillis,
) {
    private val actions = Executors.newSingleThreadExecutor()
    private val net = Executors.newSingleThreadExecutor()
    private val web = Executors.newSingleThreadExecutor()
    private val syncing = Any()
    private val working = AtomicBoolean()

    @Volatile
    private var unauthorized = false

    /** A download run is under way. */
    val busy: Boolean get() = working.get()

    // Main thread only.
    private var sink: PageSink? = null
    private var sent: Set<Long>? = null
    private var reportedAt = -REPORT_EVERY_MS
    private var reportPlanned = false
    private var ticking = false

    // `downloadProgress` once a second, while somebody can see it.
    private val tick = object : Runnable {
        override fun run() {
            if (!working.get() || sink == null || !visible()) {
                ticking = false
                return
            }
            sendProgress(downloader.meter.snapshot())
            main.postDelayed(this, PROGRESS_EVERY_MS)
        }
    }

    private val filesChanged: () -> Unit = {
        main.post {
            onSongs()
            sendSongs()
            report()
        }
    }
    private val reachChanged: (Boolean) -> Unit = { offline ->
        report()
        if (!offline) {
            onBack()
            net.execute {
                if (due()) syncAll()
                schedule()
            }
        }
    }

    init {
        store.onFiles.add(filesChanged)
        reach.listen(reachChanged)
    }

    private fun select() = store.select(prefs.serverKey, prefs.userId)

    // The page. Main thread.

    fun onPage(message: PageMessage, page: PageSink) {
        when (message) {
            is PageMessage.Hello -> hello(page)
            is PageMessage.Download -> download(CollectionKey(message.kind, message.id), message.on)
            is PageMessage.DownloadsAction -> action(message.action)
            is PageMessage.DownloadSettings -> settings(message)
            is PageMessage.Stop -> if (message.forget) signedOut()
            PageMessage.Check -> reach.check()
            else -> Unit
        }
    }

    fun detach(page: PageSink) {
        if (sink !== page) return
        sink = null
        stopTicking()
    }

    private fun hello(page: PageSink) {
        sink = page
        sent = null
        reportedAt = -REPORT_EVERY_MS
        select()
        sendSongs()
        report()
        startTicking()
        net.execute {
            if (session() != Sync.Result.OK) return@execute
            if (!web.isShutdown) web.execute { shell.update() }
            opened()
        }
    }

    /** Signed out: the downloads stay for this person, nothing else does. */
    fun signedOut() {
        status.delete()
        prefs.offlineMode = false
        jobs.cancel()
        select()
        reach.check()
    }

    /** The app came to the screen. */
    fun shown() {
        reach.check()
        startTicking()
        net.execute { opened() }
    }

    private fun opened() {
        if (due()) syncAll()
        schedule()
    }

    private fun due() = now() - prefs.downloadsSyncedAt !in 0 until SYNC_EVERY_MS

    private fun download(key: CollectionKey, on: Boolean) {
        select()
        val tapped = visible()
        actions.execute {
            if (on) {
                val owner = store.ensureOwner()
                if (owner == 0L) return@execute
                store.add(owner, key)
                jobs.daily()
                // A running job takes it up by itself; planning would stop that one.
                if (!working.get()) jobs.download(tapped)
                net.execute { syncOne(owner, key) }
            } else {
                val owner = store.owner
                if (owner == 0L) return@execute
                store.remove(owner, key)
                store.sweep(owner, playing())
                if (store.pending(owner).isEmpty()) jobs.cancel()
            }
            report()
        }
    }

    private fun action(action: PageMessage.DownloadsAction.Action) {
        select()
        val tapped = visible()
        when (action) {
            PageMessage.DownloadsAction.Action.REFRESH -> net.execute {
                syncAll()
                schedule(tapped)
            }
            PageMessage.DownloadsAction.Action.RETRY -> actions.execute {
                unauthorized = false
                if (store.owner != 0L) store.retry(store.owner)
                schedule(tapped)
                report()
            }
            PageMessage.DownloadsAction.Action.CLEAR -> actions.execute {
                val owner = store.owner
                if (owner != 0L) {
                    jobs.cancel()
                    store.clear(owner)
                    store.sweep(owner, playing())
                }
                report()
            }
            PageMessage.DownloadsAction.Action.CLEAR_OTHERS -> actions.execute {
                store.clearOthers(store.owner)
                report()
            }
        }
    }

    private fun settings(message: PageMessage.DownloadSettings) {
        message.quality?.let { prefs.downloadQuality = it }
        message.offline?.let { prefs.offlineMode = it }
        val network = message.wifiOnly != null && message.wifiOnly != prefs.wifiOnly
        message.wifiOnly?.let { prefs.wifiOnly = it }
        reach.check()
        if (network || message.offline == false) {
            actions.execute {
                // Planned anew, with the other constraint.
                jobs.cancel()
                jobs.daily()
                if (store.owner != 0L && !prefs.offlineMode && store.pending(store.owner).isNotEmpty()) jobs.download(false)
                report()
            }
        }
        report()
    }

    // With the server.

    /** Asks who is signed in there; keeps the answer for offline. */
    private fun session(): Sync.Result {
        val origin = prefs.origin ?: return Sync.Result.FAILED
        val user = prefs.userId
        val answer = try {
            api.get("/api/auth/status")
        } catch (e: ApiException) {
            return if (e.status == 401) Sync.Result.UNAUTHORIZED else Sync.Result.FAILED
        } catch (_: IOException) {
            return Sync.Result.FAILED
        } catch (_: org.json.JSONException) {
            return Sync.Result.FAILED
        }
        if (prefs.origin != origin || prefs.userId != user) return Sync.Result.FAILED
        if (user == 0L || answer.optJSONObject("user")?.optLong("id") != user) return Sync.Result.UNAUTHORIZED
        status.save(origin, answer)
        val id = answer.optString("serverId")
        if (id.isNotEmpty() && id.length <= 200) {
            prefs.setServerId(origin, id)
            store.rename(origin, id)
        }
        select()
        return Sync.Result.OK
    }

    private fun syncOne(owner: Long, key: CollectionKey) {
        synchronized(syncing) {
            if (session() != Sync.Result.OK) return
            unauthorized = sync.Run().collection(store.owner, key) == Sync.Result.UNAUTHORIZED
            store.sweep(store.owner, playing())
        }
        schedule()
        report()
    }

    /** Compares every collection, or only those never compared. */
    private fun syncAll(onlyNew: Boolean = false) {
        synchronized(syncing) {
            select()
            if (store.owner == 0L || store.collections(store.owner).isEmpty()) return
            val result = session()
            unauthorized = result == Sync.Result.UNAUTHORIZED
            if (result != Sync.Result.OK) return@synchronized
            val owner = store.owner
            var complete = true
            val run = sync.Run()
            for (collection in store.collections(owner)) {
                if (onlyNew && collection.synced) continue
                val one = run.collection(owner, collection.key)
                if (one != Sync.Result.OK) complete = false
                if (one == Sync.Result.UNAUTHORIZED) {
                    unauthorized = true
                    break
                }
            }
            if (!onlyNew) {
                sync.history(owner)
                if (complete) prefs.downloadsSyncedAt = now()
            }
            store.sweep(owner, playing())
        }
        report()
    }

    private fun schedule(tapped: Boolean = false) {
        val owner = store.owner
        if (owner == 0L || store.collections(owner).isEmpty()) return
        jobs.daily()
        // A running job takes up new songs by itself.
        if (!working.get() && !prefs.offlineMode && store.pending(owner).isNotEmpty()) jobs.download(tapped)
    }

    // The jobs. Blocking: not for the main thread.

    fun daily() {
        syncAll()
        schedule()
    }

    /** Loads what is wanted; true if the job should be planned again. */
    fun work(stop: () -> Boolean, progress: (done: Int, total: Int) -> Unit = { _, _ -> }): Boolean {
        // Another run is still winding down: later.
        if (!working.compareAndSet(false, true)) return true
        try {
            main.post { startTicking() }
            select()
            if (store.owner == 0L || prefs.offlineMode) return false
            if (store.collections(store.owner).any { !it.synced }) syncAll(onlyNew = true)
            val owner = store.owner
            report()
            val outcome = downloader.run(owner, { stop() || prefs.offlineMode }) {
                val songs = store.songs(owner)
                progress(songs.count { it.state == SongRow.DONE }, songs.size)
                report()
            }
            store.sweep(owner, playing())
            // Only a successful look at who is signed in takes this back.
            if (outcome == Downloader.Outcome.UNAUTHORIZED) unauthorized = true
            return when (outcome) {
                Downloader.Outcome.STOPPED, Downloader.Outcome.NETWORK -> !prefs.offlineMode
                // Something was added while it ended.
                Downloader.Outcome.DONE -> store.pending(owner).isNotEmpty() ||
                    store.collections(owner).any { !it.synced }
                // Again with the daily job, or when asked.
                Downloader.Outcome.NO_SPACE, Downloader.Outcome.UNAUTHORIZED -> false
            }
        } finally {
            working.set(false)
            // Before the report, so that the page hears of the end in this order.
            main.post { endProgress() }
            report()
        }
    }

    // To the page.

    private fun sendSongs() {
        val page = sink ?: return
        val songs = store.tracksOnPhone()
        val before = sent
        sent = songs
        val message = JSONObject().put("type", "downloadedSongs")
        if (before == null) {
            message.put("all", JSONArray(songs))
        } else {
            val added = songs - before
            val removed = before - songs
            if (added.isEmpty() && removed.isEmpty()) return
            message.put("added", JSONArray(added)).put("removed", JSONArray(removed))
        }
        page.send(message.toString())
    }

    private fun startTicking() {
        if (ticking || !working.get() || sink == null) return
        ticking = true
        main.postDelayed(tick, PROGRESS_EVERY_MS)
    }

    private fun stopTicking() {
        main.removeCallbacks(tick)
        ticking = false
    }

    private fun endProgress() {
        // The next run has begun already.
        if (working.get()) return
        stopTicking()
        sendProgress(Meter.Snapshot(0, 0, 0))
    }

    private fun sendProgress(now: Meter.Snapshot) {
        sink?.send(
            JSONObject().put("type", "downloadProgress").put("active", now.active)
                .put("bytes", now.bytes).put("speed", now.speed).toString(),
        )
    }

    /** `downloads` to the page, at most once a second. Any thread. */
    fun report() {
        main.post {
            if (sink == null || reportPlanned) return@post
            reportPlanned = true
            val wait = reportedAt + REPORT_EVERY_MS - SystemClock.uptimeMillis()
            if (wait <= 0) deliver() else main.postDelayed(::deliver, wait)
        }
    }

    private fun deliver() {
        reportPlanned = false
        reportedAt = SystemClock.uptimeMillis()
        if (actions.isShutdown) return
        actions.execute {
            val message = message().toString()
            main.post { sink?.send(message) }
        }
    }

    fun message(): JSONObject {
        val owner = store.owner
        val songs = if (owner == 0L) emptyList() else store.songs(owner)
        val byTrack = songs.associateBy { it.track }
        val links = if (owner == 0L) emptyMap() else store.links(owner)
        val items = JSONArray()
        for (c in if (owner == 0L) emptyList() else store.collections(owner)) {
            val own = links[c.key].orEmpty().distinct().mapNotNull(byTrack::get)
            items.put(
                JSONObject()
                    .put("kind", c.key.kind)
                    .put("id", c.key.id)
                    .put("title", c.title)
                    .put("subtitle", c.subtitle)
                    .put("albums", JSONArray(c.albums))
                    .put("songs", own.size)
                    .put("done", own.count { it.state == SongRow.DONE })
                    .put("failed", own.count { it.state == SongRow.FAILED })
                    .put("bytes", own.sumOf { it.size })
                    .put("gone", c.gone),
            )
        }
        val pending = songs.any { it.state == SongRow.WANTED } ||
            owner != 0L && store.collections(owner).any { !it.synced }
        val space = free()
        val running = working.get()
        val reason = when {
            running || !pending && !unauthorized -> null
            unauthorized -> "unauthorized"
            reach.offline -> "network"
            space + reclaimable() < Downloader.MIN_FREE -> "space"
            prefs.wifiOnly && metered() -> "wifi"
            else -> null
        }
        return JSONObject()
            .put("type", "downloads")
            .put("items", items)
            .put("quality", prefs.downloadQuality)
            .put("wifiOnly", prefs.wifiOnly)
            .put("forced", prefs.offlineMode)
            .put("offline", reach.offline)
            .put("status", if (running) "running" else if (pending || reason != null) "waiting" else "idle")
            .put("reason", reason ?: JSONObject.NULL)
            .put("bytes", songs.sumOf { it.size })
            .put("free", space)
            .put("others", store.otherBytes(owner))
    }

    fun close() {
        store.onFiles.remove(filesChanged)
        reach.unlisten(reachChanged)
        sink = null
        stopTicking()
        val pools = listOf(actions, net, web)
        pools.forEach { it.shutdownNow() }
        pools.forEach { it.awaitTermination(5, TimeUnit.SECONDS) }
    }

    /** For tests: wait until what was asked for is done. */
    fun drain() {
        repeat(2) { listOf(actions, net, web, actions).forEach { it.submit {}.get() } }
    }

    private companion object {
        const val REPORT_EVERY_MS = 1000L
        const val PROGRESS_EVERY_MS = 1000L
        const val SYNC_EVERY_MS = 15 * 60_000L
    }
}
