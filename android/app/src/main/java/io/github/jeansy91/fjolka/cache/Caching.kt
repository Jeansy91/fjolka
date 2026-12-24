package io.github.jeansy91.fjolka.cache

import android.os.Handler
import android.os.SystemClock
import io.github.jeansy91.fjolka.bridge.PageMessage
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.downloads.Jobs
import io.github.jeansy91.fjolka.player.PageSink
import org.json.JSONObject

/** The song cache as the page sees it. Main thread. */
class Caching(
    private val cache: SongCache,
    private val prefetcher: Prefetcher,
    private val prefs: Prefs,
    private val jobs: Jobs,
    private val main: Handler,
) {
    private var sink: PageSink? = null
    private var reportedAt = -REPORT_EVERY_MS
    private var reportPlanned = false
    private val deliverLater = Runnable { deliver() }
    private val cacheChanged: () -> Unit = { report() }

    init {
        cache.listeners.add(cacheChanged)
    }

    fun onPage(message: PageMessage, page: PageSink) {
        when (message) {
            is PageMessage.Hello -> {
                sink = page
                main.removeCallbacks(deliverLater)
                reportPlanned = false
                deliver()
                planLists()
            }
            is PageMessage.Cache -> change(message)
            is PageMessage.Stop -> if (message.forget) forget()
            is PageMessage.DownloadSettings, PageMessage.Check -> prefetcher.retry()
            else -> Unit
        }
    }

    fun detach(page: PageSink) {
        if (sink === page) sink = null
    }

    /** Signed out, or another server: nothing is kept. */
    fun forget() {
        jobs.cancelLists()
        cache.clear()
    }

    private fun change(message: PageMessage.Cache) {
        message.mobile?.let { prefs.cacheMobile = it }
        message.playlists?.let { prefs.cachePlaylists = it }
        message.limit?.let(cache::setLimit)
        if (message.clear) cache.clear()
        if (!prefs.cachePlaylists) cache.want(lists = emptyList())
        planLists()
        prefetcher.retry()
        report()
    }

    private fun planLists() {
        if (prefs.cachePlaylists && cache.limit > 0) jobs.lists() else jobs.cancelLists()
    }

    /** `cache` to the page, at most once a second. Any thread. */
    private fun report() {
        main.post {
            if (sink == null || reportPlanned) return@post
            reportPlanned = true
            main.postDelayed(deliverLater, (reportedAt + REPORT_EVERY_MS - SystemClock.uptimeMillis()).coerceAtLeast(0))
        }
    }

    private fun deliver() {
        reportPlanned = false
        reportedAt = SystemClock.uptimeMillis()
        sink?.send(message().toString())
    }

    fun message(): JSONObject = JSONObject()
        .put("type", "cache")
        .put("limit", cache.limit)
        .put("bytes", cache.bytes)
        .put("songs", cache.count)
        .put("mobile", prefs.cacheMobile)
        .put("playlists", prefs.cachePlaylists)

    fun close() {
        cache.listeners.remove(cacheChanged)
        main.removeCallbacks(deliverLater)
        sink = null
    }

    private companion object {
        const val REPORT_EVERY_MS = 1000L
    }
}
