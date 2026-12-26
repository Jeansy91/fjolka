@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka.player

import android.net.Uri
import android.os.Handler
import android.os.Looper
import androidx.core.net.toUri
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.Tracks
import androidx.media3.datasource.HttpDataSource
import androidx.media3.exoplayer.ExoPlayer
import io.github.jeansy91.fjolka.bridge.PageMessage
import io.github.jeansy91.fjolka.bridge.Settings
import io.github.jeansy91.fjolka.bridge.Start
import io.github.jeansy91.fjolka.cache.SongCache
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.net.Api
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.util.concurrent.Executor
import kotlin.math.abs

/** Where messages for the page go. */
fun interface PageSink {
    fun send(text: String)
}

/**
 * The queue and everything about playing it: the one owner of the ExoPlayer.
 * The page's bridge and the media session (lock screen, headset, car) both act
 * through it, so that each change of song is reported by exactly one side: a
 * message of the page is never reported here, everything else is.
 *
 * Main thread only. It lives as long as the process, so activity and service
 * can come and go around it.
 */
class PlayerController(
    val player: ExoPlayer,
    private val prefs: Prefs,
    private val api: Api,
    private val io: Executor,
    private val store: PlaybackStore,
    val outbox: ReportOutbox,
    private val clock: () -> Long,
    private val local: LocalFiles = LocalFiles.None,
    private val cache: SongCache? = null,
) : Player.Listener {
    /** The queue, parallel to the player's playlist. */
    var entries: List<Entry> = emptyList()
        private set
    var context = ""
        private set
    var radio: Radio? = null
        private set

    // While shuffled: the keys in the order to go back to.
    private var original: List<Long>? = null

    private val main = Handler(Looper.getMainLooper())
    private val play = PlayTracker(clock)
    private var nextKey = 1L

    // The radio's songs so far and whether a refill is under way or pointless.
    private var radioSeen = listOf<Long>()
    private var radioLoading = false
    private var radioDone = false
    private var radioGeneration = 0
    private var resumeAfterRefill = false

    private var page: PageSink? = null
    private var ack = 0L
    private var queueNews = false
    /** Whether the app is on screen, and since when it isn't. */
    var visible = false
        private set
    var hiddenAt: Long? = null
        private set

    /** When music last played; null if not in this process. */
    var playedAt: Long? = null
        private set
        get() = if (player.isPlaying) clock() else field

    // Songs in a row that didn't play.
    private var failures = 0
    // The current stream failed; play loads it again.
    private var broken = false
    // The entry whose cached file failed last: it is streamed anew only once.
    private var recached = 0L

    /** Told when the current song or its data changed; the service updates its buttons. */
    var onCurrentChanged: (() -> Unit)? = null

    /** Told before playback starts, i.e. before the player asks for audio focus. */
    var beforePlay: (() -> Unit)? = null

    /** Told when the music stopped. */
    var onQuiet: (() -> Unit)? = null

    /** Told when someone paused: the page, the car, a headset... */
    var onUserPause: (() -> Unit)? = null

    /** Told when someone started playback again. */
    var onUserPlay: (() -> Unit)? = null

    /** Told when the system paused: audio focus lost or the output gone. */
    var onInterrupted: ((String) -> Unit)? = null

    /** Told when playback stopped with an error, with its code for the page. */
    var onHalted: ((String) -> Unit)? = null

    /** Whether the server can't be reached: then only songs on the phone play. */
    var offline: () -> Boolean = { false }

    /** Told when a stream failed for want of the server. */
    var onStreamFailed: (() -> Unit)? = null

    /** Told of every message of the page, after it was handled. */
    var onPage: ((PageMessage, PageSink) -> Unit)? = null

    /** Told when the page is gone. */
    var onDetached: ((PageSink) -> Unit)? = null

    /** Told when the server changed. */
    var onReset: (() -> Unit)? = null

    /** Told when the app came to the screen or playback started or stopped. */
    var onActivity: (() -> Unit)? = null

    /** The downloaded file of the current entry: it must not be deleted now. */
    @Volatile
    var playingFile: File? = null
        private set

    val shuffled: Boolean get() = original != null

    /** A radio has no order of its own to mix. */
    val canShuffle: Boolean get() = entries.isNotEmpty() && radio == null

    private val sendState = Runnable { postState(queueNews) }
    private val saveLater = Runnable { save() }
    private val renewLater = Runnable { renew() }
    private val tick = object : Runnable {
        override fun run() {
            if (!visible || !player.isPlaying) return
            postState(queueNews)
            main.postDelayed(this, TICK_MS)
        }
    }
    private val autosave = object : Runnable {
        override fun run() {
            if (!player.isPlaying) return
            save()
            main.postDelayed(this, SAVE_MS)
        }
    }

    init {
        restore()
        pin()
        player.addListener(this)
        outbox.flush()
    }

    val currentIndex: Int get() = if (entries.isEmpty()) -1 else player.currentMediaItemIndex.coerceIn(0, entries.lastIndex)
    val current: Entry? get() = entries.getOrNull(currentIndex)

    /** The position in the song, which is not the stream's if that started later. */
    val positionMs: Long
        get() = current?.let { player.currentPosition.coerceAtLeast(0) + it.offsetMs } ?: 0

    // The page.

    fun onPageMessage(text: String?, sink: PageSink) {
        val message = PageMessage.parse(text) ?: return
        onPageMessage(message, sink)
    }

    fun onPageMessage(message: PageMessage, sink: PageSink) {
        page = sink
        if (message is PageMessage.Command) ack = message.seq
        when (message) {
            is PageMessage.Hello -> hello(message)
            is PageMessage.Changed -> apply(message.settings)
            is PageMessage.Queue -> pageQueue(message)
            is PageMessage.Jump -> pageJump(message.key, message.start)
            is PageMessage.Play -> play()
            is PageMessage.Pause -> pause()
            is PageMessage.Seek -> seekTo(message.positionMs)
            is PageMessage.Stop -> stop(message.forget)
            is PageMessage.Volume -> player.volume = message.volume
            is PageMessage.Car -> prefs.carAutoplay = message.autoplay
            // About the app, not about playing: see the activity.
            is PageMessage.App, is PageMessage.Update -> Unit
            PageMessage.Sync -> postState(true)
            is PageMessage.Rated -> rated(message.id, message.liked, message.disliked)
            is PageMessage.Report -> if (prefs.userId != 0L) outbox.add(message.body)
            // Downloads, offline mode and the song cache: see onPage.
            is PageMessage.Download, is PageMessage.DownloadsAction, is PageMessage.DownloadSettings, is PageMessage.Cache,
            PageMessage.Check,
            -> Unit
            is PageMessage.Theme -> {
                prefs.themeBackground = message.background
                prefs.themeDark = message.dark
                message.name?.let { prefs.themeName = it }
            }
        }
        if (message is PageMessage.Command) changed()
        onPage?.invoke(message, sink)
    }

    /** The page is gone (activity destroyed). */
    fun detach(sink: PageSink) {
        if (page === sink) page = null
        onDetached?.invoke(sink)
    }

    /** Whether the app is on screen; only then positions are sent continuously. */
    fun setVisible(visible: Boolean) {
        if (this.visible && !visible) hiddenAt = clock()
        this.visible = visible
        main.removeCallbacks(tick)
        if (visible) main.post(tick) else save()
        onActivity?.invoke()
    }

    private fun hello(message: PageMessage.Hello) {
        ack = 0
        if (prefs.userId != 0L && prefs.userId != message.userId) drop()
        prefs.userId = message.userId
        apply(message.settings)
        outbox.flush()
        // Right away: the page waits only a moment for this answer.
        postState(true, answer = true)
    }

    private fun apply(settings: Settings) {
        if (settings.quality == prefs.quality && settings.transcode == prefs.transcode && settings.range == prefs.range) return
        prefs.quality = settings.quality
        prefs.transcode = settings.transcode
        prefs.range = settings.range
        // Counts from the next song that loads: the current one goes on.
        val at = currentIndex
        if (at < 0) return
        entries = entries.mapIndexed { i, e -> if (i == at) e else build(e.key, e.track) }
        val items = entries.map(MediaItems::of)
        if (at > 0) player.replaceMediaItems(0, at, items.subList(0, at))
        if (at + 1 < items.size) player.replaceMediaItems(at + 1, items.size, items.subList(at + 1, items.size))
    }

    private fun pageQueue(message: PageMessage.Queue) {
        val known = entries.associateBy { it.key }
        val queue = message.tracks.mapIndexed { i, track ->
            val key = message.keys[i]
            known[key]?.takeIf { it.track.id == track.id }?.copy(track = track) ?: build(key, track)
        }
        nextKey = maxOf(nextKey, message.keys.max() + 1)
        val playing = current?.key
        // An edit keeps the song that plays, even if the app moved on since the page last heard.
        var target = message.index
        if (message.start == null) message.keys.indexOf(playing).takeIf { it >= 0 }?.let { target = it }
        if (radio?.id != message.radio?.id || radio?.kind != message.radio?.kind) {
            resetRadio()
            radioSeen = message.tracks.map { it.id }
        }
        radio = message.radio
        context = message.context
        original = if (radio == null) message.original else null
        setQueue(queue, target)
        onCurrentChanged?.invoke()
        val entry = current ?: return
        val start = message.start
        if (start != null) {
            begin(entry, start)
        } else if (entry.key != playing) {
            play.start(entry, context)
        } else {
            play.context = context
            play.update(entry)
        }
    }

    private fun pageJump(key: Long, start: Start) {
        val at = entries.indexOfFirst { it.key == key }
        if (at < 0) return
        // The page reports the play it leaves; no report here.
        if (at != currentIndex) {
            play.start(entries[at], context)
            player.seekTo(at, 0)
            tidy()
        }
        begin(entries[at], start)
    }

    // Take over position and play report from the page.
    private fun begin(entry: Entry, start: Start) {
        failures = 0
        play.start(entry, context, start.startedAt, start.listenedMs)
        seekTo(start.positionMs)
        if (start.play) play() else pause()
        play.count(player.isPlaying)
    }

    /** Puts a new list into the player without interrupting the song at `index` if it plays already. */
    private fun setQueue(queue: List<Entry>, index: Int) {
        val old = entries
        val at = currentIndex
        val target = queue[index]
        if (at >= 0 && old[at].key == target.key && old[at].track.id == target.track.id) {
            val kept = queue.toMutableList()
            kept[index] = old[at].copy(track = target.track)
            entries = kept
            if (old[at].track.json.toString() != target.track.json.toString()) {
                player.replaceMediaItem(at, MediaItems.of(kept[index]))
            }
            // Songs next to the current one that stay keep what is buffered.
            var before = 0
            while (before < minOf(at, index) && old[at - 1 - before].url == kept[index - 1 - before].url &&
                old[at - 1 - before].key == kept[index - 1 - before].key
            ) before++
            var after = 0
            while (at + 1 + after < old.size && index + 1 + after < kept.size &&
                old[at + 1 + after].url == kept[index + 1 + after].url && old[at + 1 + after].key == kept[index + 1 + after].key
            ) after++
            player.replaceMediaItems(at + 1 + after, old.size, kept.subList(index + 1 + after, kept.size).map(MediaItems::of))
            player.replaceMediaItems(0, at - before, kept.subList(0, index - before).map(MediaItems::of))
        } else {
            entries = queue
            broken = false
            // Set first, so that the change of song isn't taken for one to report.
            play.start(target, context)
            player.setMediaItems(queue.map(MediaItems::of), index, 0)
        }
    }

    // What both the page and the session ask for.

    /** `byListener` is false for what the app starts by itself. */
    fun play(byListener: Boolean = true) {
        var entry = current ?: return
        if (byListener) onUserPlay?.invoke()
        // Nothing loaded yet or given up: a song that isn't on the phone can't start offline.
        val idle = broken || player.playbackState == Player.STATE_IDLE
        if (idle && !playable(entry) && offline() && skipToLocal()) entry = current ?: return
        val stored = idle && !entry.local &&
            (local.file(entry.track.id) != null || entry.offsetMs > 0 && cached(entry))
        if (broken || stored) {
            broken = false
            failures = 0
            load(currentIndex, entry.copy(forced = false), positionMs)
        }
        if (player.playbackState == Player.STATE_IDLE) player.prepare()
        if (player.playbackState == Player.STATE_ENDED) player.seekTo(currentIndex, 0)
        if (!player.playWhenReady) beforePlay?.invoke()
        player.playWhenReady = true
        outbox.flush()
    }

    fun pause() {
        onUserPause?.invoke()
        resumeAfterRefill = false
        player.playWhenReady = false
    }

    fun prepare() {
        if (entries.isNotEmpty()) player.prepare()
    }

    /** Seek within the current song. A live transcode is asked for anew from there. */
    fun seekTo(to: Long) {
        val entry = current ?: return
        val at = currentIndex
        val target = to.coerceIn(0, if (entry.track.durationMs > 0) entry.track.durationMs else Long.MAX_VALUE / 2)
        val seekable = player.isCurrentMediaItemSeekable && player.duration != C.TIME_UNSET
        when {
            // The original, or a finished transcode: the player can seek it.
            !entry.transcoded || entry.offsetMs == 0L && seekable -> player.seekTo(at, target - entry.offsetMs)
            // Already there, e.g. the start of a stream that isn't loaded yet.
            abs(target - positionMs) < SAME_MS -> Unit
            else -> load(at, entry, target)
        }
    }

    // Replaces the stream of the current entry and goes to `positionMs` of the song.
    private fun load(at: Int, entry: Entry, positionMs: Long) {
        val offset = if (positionMs < SAME_MS) 0 else positionMs
        val whole = build(entry.key, entry.track, entry.forced)
        val stored = !whole.local && whole.cacheKey?.let { cache?.has(it) } == true
        val next = when {
            whole.local -> whole
            // All of it is here: that one can be sought.
            stored -> whole.copy(source = entry.source)
            else -> {
                val source = source(entry.track, entry.forced, offset)
                entry.copy(
                    url = source.url, transcoded = source.transcoded, offsetMs = if (source.transcoded) offset else 0,
                    local = false, cacheKey = cacheKey(entry.track, source.url),
                )
            }
        }
        // The player keeps a source whose address stays: stopped, it opens it anew.
        val reopen = stored && entries[at].url == next.url && player.playbackState != Player.STATE_IDLE
        entries = entries.toMutableList().also { it[at] = next }
        if (reopen) player.stop()
        player.replaceMediaItem(at, MediaItems.of(next))
        player.seekTo(at, positionMs - next.offsetMs)
        if (reopen) player.prepare()
        pin()
    }

    /** Lock screen, headset or car go to another song; the app reports the one it leaves. */
    fun skipTo(index: Int, positionMs: Long = 0) {
        if (index !in entries.indices) return
        if (index == currentIndex) {
            seekTo(positionMs)
            return
        }
        finishPlay(true)
        play.start(entries[index], context)
        failures = 0
        broken = false
        player.seekTo(index, 0)
        tidy()
        if (positionMs > 0) seekTo(positionMs)
        if (player.playbackState == Player.STATE_IDLE && player.playWhenReady) player.prepare()
    }

    /** A new queue chosen outside the page (car, another controller). */
    fun startQueue(tracks: List<Track>, index: Int, source: QueueSource, positionMs: Long = 0) {
        if (tracks.isEmpty()) return
        val from = (index - BEFORE).coerceIn(0, maxOf(tracks.size - WINDOW, 0))
        val window = tracks.subList(from, minOf(from + WINDOW, tracks.size))
        finishPlay(true)
        context = source.context
        resetRadio()
        radio = source.radio
        original = null
        radioSeen = window.map { it.id }
        failures = 0
        broken = false
        entries = window.map { build(nextKey++, it) }
        if (radio == null) {
            original = source.original?.mapNotNull { entries.getOrNull(it - from)?.key }?.takeIf { it.size == entries.size }
        }
        val at = (index - from).coerceIn(0, window.lastIndex)
        play.start(entries[at], context)
        player.setMediaItems(entries.map(MediaItems::of), at, 0)
        if (positionMs > 0) seekTo(positionMs)
        external()
    }

    /** Songs added by a controller. */
    fun add(index: Int, tracks: List<Track>) {
        if (tracks.isEmpty()) return
        if (entries.isEmpty()) {
            startQueue(tracks, 0, QueueSource(""))
            return
        }
        val at = index.coerceIn(0, entries.size)
        val added = tracks.take(WINDOW).map { build(nextKey++, it) }
        val playing = current?.key
        val next = at == currentIndex + 1
        original = original?.toMutableList()?.also {
            // "Play next" stays behind the current song in the original order too.
            it.addAll(if (next) it.indexOf(playing) + 1 else it.size, added.map(Entry::key))
        }
        entries = entries.toMutableList().also { it.addAll(at, added) }
        player.addMediaItems(at, added.map(MediaItems::of))
        external()
    }

    fun remove(from: Int, to: Int) {
        val end = minOf(to, entries.size)
        if (from < 0 || from >= end) return
        if (currentIndex in from until end) finishPlay(true)
        val gone = entries.subList(from, end).mapTo(HashSet()) { it.key }
        original = original?.filterNot { it in gone }
        entries = entries.toMutableList().also { it.subList(from, end).clear() }
        player.removeMediaItems(from, end)
        external()
    }

    fun move(from: Int, to: Int, newIndex: Int) {
        if (from < 0 || to > entries.size || from >= to) return
        val list = entries.toMutableList()
        val moved = list.subList(from, to).toList()
        list.subList(from, to).clear()
        list.addAll(newIndex.coerceIn(0, list.size), moved)
        entries = list
        player.moveMediaItems(from, to, newIndex)
        external()
    }

    /**
     * Random order on or off, like in the web app: the current song plays on,
     * the songs after it are mixed; off brings the original order back.
     */
    fun toggleShuffle() {
        if (!canShuffle) return
        val at = currentIndex
        val playing = entries[at]
        val back = original
        val order = if (back == null) {
            original = entries.map { it.key }
            val head = entries.subList(0, at + 1)
            // The songs just heard keep their artists' distance from the mix.
            head + Shuffle.of(entries.subList(at + 1, entries.size), head.takeLast(Shuffle.ARTIST_GAP - 1).map { it.track }) { it.track }
        } else {
            original = null
            val byKey = entries.associateBy { it.key }
            back.mapNotNull(byKey::get)
        }
        setQueue(order, order.indexOfFirst { it.key == playing.key })
        external()
    }

    /** Stop and forget the queue without a report: the page has reported or handed on the play. */
    private fun stop(forget: Boolean) {
        drop()
        if (forget) {
            outbox.clear()
            prefs.userId = 0
        }
    }

    private fun drop() {
        play.start(null, "")
        entries = emptyList()
        context = ""
        radio = null
        original = null
        resetRadio()
        broken = false
        failures = 0
        player.playWhenReady = false
        player.stop()
        player.clearMediaItems()
        main.removeCallbacks(saveLater)
        store.delete()
        onCurrentChanged?.invoke()
    }

    /** The server changed: nothing of the old one is kept. */
    fun reset() {
        drop()
        page = null
        ack = 0
        prefs.userId = 0
        onReset?.invoke()
    }

    /** The app is being closed: report what was heard, but the play may go on later. */
    fun closing() {
        play.count(player.isPlaying)
        play.report(movedOn = false, keep = true)?.let(outbox::add)
        save()
    }

    fun toggleLike() {
        val track = current?.track ?: return
        val liked = !track.liked
        rate("/api/likes/${track.id}", liked) {
            setRating(track.id) { it.withRating(liked, it.disliked && !liked) }
            external()
        }
    }

    /** A song that is newly disliked is left, like with the skip button. */
    fun toggleDislike() {
        val track = current?.track ?: return
        val disliked = !track.disliked
        rate("/api/dislikes/${track.id}", disliked) {
            val newly = disliked && entries.any { it.track.id == track.id && !it.track.disliked }
            setRating(track.id) { it.withRating(it.liked && !disliked, disliked) }
            external()
            if (newly) leave(track.id)
        }
    }

    // `done` runs only if the server took it: else the buttons keep showing what it has.
    private fun rate(path: String, on: Boolean, done: () -> Unit) {
        io.execute {
            try {
                api.send(if (on) "PUT" else "DELETE", path)
                main.post(done)
            } catch (_: IOException) {
            }
        }
    }

    // The page has rated a song itself: only the entries follow, for the buttons.
    private fun rated(id: Long, liked: Boolean, disliked: Boolean) {
        setRating(id) { it.withRating(liked, disliked) }
        onCurrentChanged?.invoke()
        main.removeCallbacks(saveLater)
        main.postDelayed(saveLater, SAVE_SOON_MS)
    }

    private fun setRating(id: Long, change: (Track) -> Track) {
        entries = entries.mapIndexed { i, e ->
            if (e.track.id != id) {
                e
            } else {
                e.copy(track = change(e.track)).also {
                    player.replaceMediaItem(i, MediaItems.of(it))
                    play.update(it)
                }
            }
        }
    }

    // Away from a disliked song. A generated queue doesn't bring it again either.
    private fun leave(id: Long) {
        if (GENERATED.any(context::startsWith)) {
            for (i in entries.lastIndex downTo currentIndex + 1) {
                if (entries[i].track.id == id) remove(i, i + 1)
            }
        }
        if (current?.track?.id != id) return
        if (currentIndex < entries.lastIndex) {
            skipTo(currentIndex + 1)
        } else {
            val wanted = player.playWhenReady
            pause()
            refill()
            // Like at the end of the queue: a radio goes on once its songs arrive.
            resumeAfterRefill = wanted && radioLoading
        }
    }

    fun startRadioOfCurrent() {
        val track = current?.track ?: return
        val range = prefs.range
        io.execute {
            try {
                val batch = api.radio("track", track.id, range)
                main.post {
                    startQueue(batch.tracks, 0, QueueSource(batch.context, Radio("track", track.id, batch.label)))
                    prepare()
                    play()
                }
            } catch (_: IOException) {
                main.post { sendError("offline") }
            }
        }
    }

    // What the player does.

    override fun onMediaItemTransition(mediaItem: MediaItem?, reason: Int) {
        val tag = MediaItems.entry(mediaItem) ?: return
        val entry = entries.firstOrNull { it.key == tag.key } ?: return
        play.count(player.isPlaying)
        // The controller's own changes have set the tracker already; this is the player moving on.
        if (entry.key != play.key) {
            finishPlay(reason != Player.MEDIA_ITEM_TRANSITION_REASON_AUTO)
            play.start(entry, context)
            play.count(player.isPlaying)
            broken = false
            recached = 0
            tidy()
        }
        refill()
        onCurrentChanged?.invoke()
        changed()
        if (offline()) main.post(::avoidStream)
    }

    // Offline, a song that isn't on the phone is passed over.
    private fun avoidStream() {
        val entry = current ?: return
        if (offline() && !playable(entry) && player.playWhenReady) skipToLocal()
    }

    // The whole song is in the cache, in the stream that would be asked for.
    private fun cached(entry: Entry): Boolean {
        val whole = build(entry.key, entry.track, entry.forced)
        return !whole.local && whole.cacheKey?.let { cache?.has(it) } == true
    }

    private fun playable(entry: Entry) = entry.local || cached(entry)

    /** Goes to the next song of the queue that is on the phone; false if there is none. */
    private fun skipToLocal(): Boolean {
        val at = currentIndex
        if (at < 0) return false
        val next = (at + 1..entries.lastIndex).firstOrNull { local.file(entries[it].track.id) != null || cached(entries[it]) }
            ?: return false
        val target = build(entries[next].key, entries[next].track, entries[next].forced)
        if (target.url != entries[next].url) {
            entries = entries.toMutableList().also { it[next] = target }
            player.replaceMediaItem(next, MediaItems.of(target))
        }
        // What was heard of the song that is left is a play; a song passed over isn't.
        finishPlay(false)
        play.start(target, context)
        failures = 0
        broken = false
        player.seekTo(next, 0)
        tidy()
        player.prepare()
        changed()
        return true
    }

    /** The downloaded songs changed: the entries that aren't playing follow, shortly. */
    fun localChanged() {
        main.removeCallbacks(renewLater)
        main.postDelayed(renewLater, RENEW_MS)
    }

    private fun renew() {
        val at = currentIndex
        if (at < 0) return
        val next = entries.mapIndexed { i, e ->
            if (i == at) e else build(e.key, e.track, e.forced).takeIf { it.url != e.url } ?: e
        }
        val old = entries
        entries = next
        // Runs of changed entries, so that the others keep what is buffered.
        var from = 0
        while (from < next.size) {
            var to = from
            while (to < next.size && next[to] !== old[to]) to++
            if (to > from) player.replaceMediaItems(from, to, next.subList(from, to).map(MediaItems::of))
            from = to + 1
        }
    }

    // A stream that started in the middle must start at the beginning when the song comes up again.
    private fun tidy() {
        val at = currentIndex
        entries.forEachIndexed { i, e ->
            if (i != at && e.offsetMs > 0) {
                val whole = build(e.key, e.track, e.forced)
                entries = entries.toMutableList().also { it[i] = whole }
                player.replaceMediaItem(i, MediaItems.of(whole))
            }
        }
    }

    override fun onIsPlayingChanged(isPlaying: Boolean) {
        if (!isPlaying) {
            playedAt = clock()
            onQuiet?.invoke()
        }
        play.count(isPlaying)
        onActivity?.invoke()
        main.removeCallbacks(tick)
        main.removeCallbacks(autosave)
        if (isPlaying) {
            main.postDelayed(tick, TICK_MS)
            main.postDelayed(autosave, SAVE_MS)
        }
        changed()
    }

    override fun onPlayWhenReadyChanged(playWhenReady: Boolean, reason: Int) {
        if (!playWhenReady) {
            if (reason == Player.PLAY_WHEN_READY_CHANGE_REASON_AUDIO_FOCUS_LOSS) onInterrupted?.invoke("audio focus lost")
            if (reason == Player.PLAY_WHEN_READY_CHANGE_REASON_AUDIO_BECOMING_NOISY) onInterrupted?.invoke("output gone")
        }
        changed()
    }

    override fun onPlaybackStateChanged(playbackState: Int) {
        if (playbackState == Player.STATE_ENDED && entries.isNotEmpty()) main.post(::ended)
        changed()
    }

    // The queue ran out: report, then the last song at its start, paused.
    private fun ended() {
        if (player.playbackState != Player.STATE_ENDED || entries.isEmpty()) return
        val wanted = player.playWhenReady
        play.count(false)
        finishPlay(false)
        player.playWhenReady = false
        val at = entries.lastIndex
        play.start(entries[at], context)
        if (entries[at].offsetMs > 0) load(at, entries[at], 0) else player.seekTo(at, 0)
        refill()
        // A radio whose songs are still on the way goes on once they arrive.
        resumeAfterRefill = wanted && radioLoading
        changed()
    }

    override fun onPositionDiscontinuity(old: Player.PositionInfo, new: Player.PositionInfo, reason: Int) = changed()

    override fun onTracksChanged(tracks: Tracks) {
        // Audio no decoder handles (e.g. ALAC) would otherwise "play" in silence.
        if (tracks.containsType(C.TRACK_TYPE_AUDIO) && !tracks.isTypeSupported(C.TRACK_TYPE_AUDIO)) {
            main.post(::unreadable)
        }
    }

    override fun onPlayerError(error: PlaybackException) {
        val entry = current ?: return
        if (fromCache(entry, error)) return cacheFailed(entry)
        // The device's audio output failing says nothing against the file.
        if (current?.local == true) return if (error.errorCode in FILE_ERRORS) localFailed() else giveUp()
        val status = (error.cause as? HttpDataSource.InvalidResponseCodeException)?.responseCode
        when {
            status == 401 -> halt("unauthorized")
            status != null && (status >= 500 || status == 408 || status == 429) -> lostStream()
            status != null -> unreadable()
            error.errorCode in OFFLINE_ERRORS -> lostStream()
            else -> unreadable()
        }
    }

    // Network errors can't come from a file.
    private fun fromCache(entry: Entry, error: PlaybackException) =
        !entry.local && entry.offsetMs == 0L && entry.key != recached && error.errorCode in FILE_ERRORS &&
            error.cause !is HttpDataSource.HttpDataSourceException && entry.cacheKey?.let { cache?.has(it) } == true

    private fun cacheFailed(entry: Entry) {
        val at = positionMs
        recached = entry.key
        entry.cacheKey?.let { cache?.broken(it) }
        reload(entry, at)
    }

    private fun lostStream() {
        onStreamFailed?.invoke()
        if (!skipToLocal()) halt("offline")
    }

    // The file is missing or doesn't play: the stream, once; the song is loaded again.
    private fun localFailed() {
        val entry = current ?: return
        val at = positionMs
        local.broken(entry.track.id)
        reload(entry.copy(local = false, forced = false), at)
    }

    private fun reload(entry: Entry, at: Long) {
        load(currentIndex, entry, at)
        if (offline()) {
            if (!skipToLocal()) halt("offline")
        } else {
            player.prepare()
        }
        changed()
    }

    // Pause where we are; play prepares again.
    private fun halt(code: String) {
        val entry = current ?: return
        val at = positionMs
        player.playWhenReady = false
        // A live transcode can only go on by asking for one that starts there.
        if (entry.transcoded) load(currentIndex, entry, at)
        sendError(code)
        onHalted?.invoke(code)
        changed()
    }

    // This stream doesn't play: once as a transcode, then give the song up.
    private fun unreadable() {
        val entry = current ?: return
        if (entry.local) return localFailed()
        val at = currentIndex
        if (!entry.transcoded && !entry.forced && prefs.transcode) {
            load(at, entry.copy(forced = true), positionMs)
            player.prepare()
            return
        }
        if (++failures >= MAX_FAILURES || at >= entries.lastIndex) return giveUp()
        sendError("skipped", entry.track.title)
        finishPlay(false)
        play.start(entries[at + 1], context)
        player.seekTo(at + 1, 0)
        tidy()
        player.prepare()
        changed()
    }

    private fun giveUp() {
        val entry = current ?: return
        broken = true
        player.playWhenReady = false
        player.stop()
        sendError("unplayable", entry.track.title)
        changed()
    }

    private fun finishPlay(movedOn: Boolean) {
        play.count(player.isPlaying)
        play.report(movedOn)?.let(outbox::add)
    }

    // Radio.

    private fun resetRadio() {
        radioGeneration++
        radioLoading = false
        radioDone = false
        radioSeen = emptyList()
        resumeAfterRefill = false
    }

    // Only without a page does a radio get this low; the page refills earlier.
    private fun refill() {
        val station = radio ?: return
        if (radioLoading || radioDone || entries.size - 1 - currentIndex > REFILL_AT) return
        radioLoading = true
        val generation = radioGeneration
        val queued = entries.map { it.track.id }
        val exclude = (radioSeen + queued).asReversed().distinct().asReversed().takeLast(EXCLUDE_MAX)
        val range = prefs.range
        io.execute {
            val batch = try {
                api.radio(station.kind, station.id, range, exclude, queued.lastOrNull())
            } catch (_: IOException) {
                null // The next change of song tries again.
            }
            main.post {
                if (generation != radioGeneration) return@post
                radioLoading = false
                if (batch != null) append(batch.tracks)
            }
        }
    }

    private fun append(tracks: List<Track>) {
        if (tracks.isEmpty()) {
            radioDone = true
            return
        }
        radioSeen = (radioSeen + tracks.map { it.id }).takeLast(EXCLUDE_MAX)
        val wasLast = currentIndex == entries.lastIndex
        add(entries.size, tracks)
        // Keep the window the page accepts.
        val excess = minOf(entries.size - WINDOW, currentIndex - BEFORE)
        if (excess > 0) remove(0, excess)
        if (resumeAfterRefill && wasLast) {
            resumeAfterRefill = false
            skipTo(currentIndex + 1)
            play()
        }
    }

    // The state.

    private fun external() {
        queueNews = true
        onCurrentChanged?.invoke()
        changed()
    }

    private fun pin() {
        playingFile = current?.takeIf { it.local }?.let { entry -> entry.url.toUri().path?.let(::File) }
    }

    private fun changed() {
        pin()
        main.removeCallbacks(sendState)
        main.post(sendState)
        main.removeCallbacks(saveLater)
        main.postDelayed(saveLater, SAVE_SOON_MS)
    }

    private fun postState(withQueue: Boolean, answer: Boolean = false) {
        val sink = page ?: return
        val entry = current
        val state = JSONObject()
            .put("type", "state")
            .put("ack", ack)
            .put("key", entry?.key ?: JSONObject.NULL)
            .put("index", maxOf(currentIndex, 0))
            .put("position", positionMs / 1000.0)
            .put("duration", durationMs() / 1000.0)
            .put("playing", entry != null && player.playWhenReady && player.playbackState != Player.STATE_ENDED)
            .put("buffering", player.playWhenReady && player.playbackState == Player.STATE_BUFFERING)
            .put("startedAt", play.startedAt)
            .put("listenedMs", play.listenedMs)
        if (answer) state.put("carAutoplay", prefs.carAutoplay)
        if (withQueue && entry != null) {
            state.put("queue", queueJson())
            queueNews = false
        }
        sink.send(state.toString())
    }

    private fun durationMs(): Long {
        val entry = current ?: return 0
        if (entry.track.durationMs > 0) return entry.track.durationMs
        return player.duration.takeIf { it != C.TIME_UNSET }?.plus(entry.offsetMs) ?: 0
    }

    private fun queueJson(): JSONObject = JSONObject()
        .put("tracks", JSONArray(entries.map { it.track.json }))
        .put("keys", JSONArray(entries.map { it.key }))
        .put("context", context)
        .put("radio", radio?.json() ?: JSONObject.NULL)
        .put("original", original?.let(::JSONArray) ?: JSONObject.NULL)

    private fun sendError(code: String, title: String? = null) {
        page?.send(JSONObject().put("type", "error").put("code", code).putOpt("title", title).toString())
    }

    // Storage.

    fun save() {
        main.removeCallbacks(saveLater)
        if (entries.isEmpty()) return
        play.count(player.isPlaying)
        store.save(
            queueJson()
                .put("origin", prefs.origin)
                .put("userId", prefs.userId)
                .put("index", currentIndex)
                .put("radioSeen", JSONArray(radioSeen))
                .put("position", positionMs)
                .put("startedAt", play.startedAt)
                .put("listenedMs", play.listenedMs),
        )
    }

    /** For tests: wait until what was saved is on disk. */
    fun awaitSaved() = store.drain()

    private fun restore() {
        val saved = store.load() ?: return
        if (saved.optString("origin") != prefs.origin || saved.optLong("userId") != prefs.userId) return
        val tracks = Api.tracksOf(saved.optJSONArray("tracks"))
        val keys = saved.optJSONArray("keys") ?: return
        if (tracks.isEmpty() || keys.length() != tracks.size) return
        entries = tracks.mapIndexed { i, t -> build(keys.optLong(i), t) }
        nextKey = entries.maxOf { it.key } + 1
        context = saved.optString("context")
        radio = Radio.from(saved.optJSONObject("radio"))
        original = saved.optJSONArray("original")?.let { order -> List(order.length()) { order.optLong(it) } }
            ?.takeIf { radio == null && it.toSet() == entries.mapTo(HashSet()) { e -> e.key } }
        val seen = saved.optJSONArray("radioSeen")
        radioSeen = List(seen?.length() ?: 0) { seen!!.getLong(it) }
        val at = saved.optInt("index").coerceIn(0, entries.lastIndex)
        play.start(entries[at], context, saved.optString("startedAt"), saved.optLong("listenedMs"))
        // Not prepared: nothing is loaded until someone presses play.
        player.setMediaItems(entries.map(MediaItems::of), at, 0)
        val position = saved.optLong("position")
        if (position > 0) seekTo(position)
    }

    // Streams.

    private fun source(track: Track, forced: Boolean, offsetMs: Long) =
        StreamSource.of(prefs.origin.orEmpty(), track, prefs.quality, prefs.transcode, forced, offsetMs)

    /** An entry with the stream the current settings give. */
    fun build(key: Long, track: Track, forced: Boolean = false, queue: QueueSource? = null): Entry {
        local.file(track.id)?.let {
            return Entry(key, track, Uri.fromFile(it).toString(), transcoded = false, source = queue, local = true)
        }
        val stream = source(track, forced, 0)
        return Entry(key, track, stream.url, stream.transcoded, forced, source = queue, cacheKey = cacheKey(track, stream.url))
    }

    private fun cacheKey(track: Track, url: String) = SongCache.key(prefs.serverKey.orEmpty(), track, url)

    private companion object {
        const val WINDOW = 1000
        const val BEFORE = 100
        const val REFILL_AT = 2
        const val EXCLUDE_MAX = 500
        const val MAX_FAILURES = 5
        const val TICK_MS = 500L
        const val SAVE_MS = 5000L
        const val SAVE_SOON_MS = 1000L
        const val SAME_MS = 100L
        /** How the contexts of queues the server made up start. */
        val GENERATED = listOf("radio:", "mix:", "theme:")
        const val RENEW_MS = 500L
        /** Reading, parsing and decoding. */
        val FILE_ERRORS = 2000 until 5000
        val OFFLINE_ERRORS = setOf(
            PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_FAILED,
            PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_TIMEOUT,
            PlaybackException.ERROR_CODE_IO_UNSPECIFIED,
            PlaybackException.ERROR_CODE_IO_CLEARTEXT_NOT_PERMITTED,
        )
    }
}
