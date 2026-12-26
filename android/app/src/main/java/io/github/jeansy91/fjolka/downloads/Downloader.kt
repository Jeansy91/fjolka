package io.github.jeansy91.fjolka.downloads

import android.media.MediaExtractor
import android.media.MediaFormat
import android.os.SystemClock
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.net.ApiException
import io.github.jeansy91.fjolka.net.ServerHttp
import io.github.jeansy91.fjolka.player.StreamSource
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.net.HttpURLConnection
import java.util.concurrent.Callable
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.ConcurrentLinkedQueue
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicReference

/** How long the audio in a file is; null if it is none. */
fun interface AudioCheck {
    fun durationMs(file: File): Long?

    companion object {
        val EXTRACTOR = AudioCheck { file ->
            val extractor = MediaExtractor()
            try {
                extractor.setDataSource(file.path)
                (0 until extractor.trackCount).map(extractor::getTrackFormat)
                    .firstOrNull { it.containsKey(MediaFormat.KEY_DURATION) }
                    ?.getLong(MediaFormat.KEY_DURATION)?.div(1000)
            } catch (_: Exception) {
                null
            } finally {
                extractor.release()
            }
        }
    }
}

/**
 * Loads the wanted songs, six at a time, at background priority: the server
 * may ask to come back later. A song counts only when it is complete; a broken
 * off original goes on where it stopped. Blocking.
 */
class Downloader(
    private val store: DownloadStore,
    private val http: ServerHttp,
    private val prefs: Prefs,
    check: AudioCheck,
    private val free: () -> Long,
    /** Asks whether the server still answers, after a transfer failed. */
    private val reachable: () -> Boolean,
    private val pause: (Long) -> Unit = Thread::sleep,
    /** What can give way when the phone gets full. */
    makeRoom: (Long) -> Unit = {},
    /** Told what comes in, for the page. */
    val meter: Meter = Meter(SystemClock::elapsedRealtime),
) {
    enum class Outcome { DONE, STOPPED, NO_SPACE, UNAUTHORIZED, NETWORK }

    private val files = FileFetch(http, check, free, makeRoom = makeRoom)
    // Covers on their way in.
    private val loadingCovers = ConcurrentHashMap.newKeySet<String>()

    /** Works until nothing is wanted any more or something stops it. */
    fun run(owner: Long, stop: () -> Boolean, changed: () -> Unit): Outcome {
        val end = AtomicReference<Outcome>()
        val halted = { stop() || end.get() != null || store.owner != owner }
        val pool = Executors.newFixedThreadPool(PARALLEL)
        try {
            var last = emptyList<Long>()
            while (!halted()) {
                val pending = store.pending(owner)
                // No progress at all would otherwise go round for ever.
                if (pending.isEmpty() || pending.map { it.track } == last) break
                last = pending.map { it.track }
                val queue = ConcurrentLinkedQueue(pending)
                val worker = Callable {
                    while (!halted()) {
                        val song = queue.poll() ?: break
                        one(owner, song, halted)?.let { end.compareAndSet(null, it) }
                        // One at a time, so that the progress never goes back.
                        synchronized(queue) { changed() }
                    }
                }
                pool.invokeAll(List(PARALLEL) { worker }).forEach { it.get() }
            }
            if (!halted()) covers(owner, halted)
        } finally {
            pool.shutdownNow()
        }
        return end.get() ?: if (stop()) Outcome.STOPPED else Outcome.DONE
    }

    // Null when the song is dealt with; otherwise why everything has to stop.
    private fun one(owner: Long, song: SongRow, halted: () -> Boolean): Outcome? {
        val track = SongRow.track(song.json)
        val origin = prefs.origin ?: return Outcome.NETWORK
        // A file that didn't play is asked for as a transcode.
        val force = song.broken > 0 && prefs.transcode
        if (track == null || !prefs.transcode && !StreamSource.playable(track.format)) {
            store.failed(owner, song.track, forGood = true)
            return null
        }
        val source = StreamSource.of(origin, track, prefs.downloadQuality, prefs.transcode, force)
        var tries = song.fails
        while (!halted()) {
            try {
                fetch(owner, song, track, source.url, source.transcoded, halted)
                cover(owner, track)
                return null
            } catch (_: FileFetch.Stopped) {
                break
            } catch (_: FileFetch.NoSpace) {
                return Outcome.NO_SPACE
            } catch (e: FileFetch.Busy) {
                // The server has no slot free: nothing against the song.
                pause(e.seconds * 1000L)
                continue
            } catch (e: ApiException) {
                if (e.status == 401) return Outcome.UNAUTHORIZED
                tries = store.failed(owner, song.track)
            } catch (_: IOException) {
                if (halted()) break
                // Without a server this is nothing against the song.
                if (!reachable()) return Outcome.NETWORK
                tries = store.failed(owner, song.track)
            }
            if (tries >= SongRow.TRIES) break
            pause(RETRY_MS)
        }
        return null
    }

    private fun fetch(
        owner: Long,
        song: SongRow,
        track: Track,
        url: String,
        transcoded: Boolean,
        halted: () -> Boolean,
    ) {
        files.need()
        val dir = store.audioDir(owner)
        val part = File(dir, "${song.track}.part")
        val note = File(dir, "${song.track}.note")
        // What the part was loaded from, to know whether it is still the same file.
        val before = try {
            JSONObject(note.readText())
        } catch (_: Exception) {
            JSONObject()
        }
        val have = part.length()
        val validator = before.optString("validator")
        val resume = !transcoded && have > 0 && validator.isNotEmpty() &&
            before.optString("url") == url && before.optString("signature") == song.signature
        val headers = mutableMapOf("Accept-Encoding" to "identity", "X-Fjolka-Priority" to "background")
        if (resume) {
            headers["Range"] = "bytes=$have-"
            headers["If-Range"] = validator
        }
        var present = 0L
        var transfer: Meter.Transfer? = null
        try {
            files.load(
                url, part, track.durationMs, halted, headers,
                discard = { discard(part, note) },
                wrote = { count -> (transfer ?: meter.begin(present).also { transfer = it }).add(count) },
            ) { connection, _ ->
                if (connection.responseCode == 206) present = have
                note.writeText(
                    JSONObject().put("url", url).put("signature", song.signature)
                        .put("validator", validator(connection)).toString(),
                )
            }
        } finally {
            transfer?.end()
        }
        note.delete()
        val extension = if (transcoded) "opus" else track.format.filter { it.isLetterOrDigit() }.take(5).ifEmpty { "audio" }
        store.finished(owner, song, part, "${song.track}-${java.lang.Long.toHexString(System.nanoTime())}.$extension")
    }

    private fun discard(part: File, note: File) {
        part.delete()
        note.delete()
    }

    // If-Range takes no weak ETag.
    private fun validator(connection: HttpURLConnection): String =
        connection.getHeaderField("ETag")?.takeIf { !it.startsWith("W/") }
            ?: connection.getHeaderField("Last-Modified").orEmpty()

    // Covers that are missing, e.g. because the artwork changed.
    private fun covers(owner: Long, halted: () -> Boolean) {
        store.songs(owner).filter { it.file != null }.mapNotNull { SongRow.track(it.json) }
            .distinctBy { it.albumId }.forEach { if (!halted()) cover(owner, it) }
    }

    private fun cover(owner: Long, track: Track) {
        if (!track.hasCover) return
        val origin = prefs.origin ?: return
        val file = File(store.coverDir(owner), "${track.albumId}-${track.coverRev}")
        // Songs of one album may finish at the same time.
        if (file.isFile || !loadingCovers.add(file.path)) return
        var part: File? = null
        try {
            val connection = http.open("$origin/api/albums/${track.albumId}/cover?size=512&v=${track.coverRev}")
            try {
                if (connection.responseCode != 200) return
                val temp = File.createTempFile("cover", ".part", store.coverDir(owner)).also { part = it }
                connection.inputStream.use { input -> temp.outputStream().use { input.copyTo(it) } }
                if (temp.length() in 1..MAX_COVER) temp.renameTo(file)
            } finally {
                connection.disconnect()
            }
        } catch (_: IOException) {
            // A song without a picture is still a song.
        } finally {
            part?.delete()
            loadingCovers.remove(file.path)
        }
    }

    companion object {
        /** Below this much free space downloads pause. */
        const val MIN_FREE = 500L * 1024 * 1024
        private const val PARALLEL = 6
        private const val RETRY_MS = 2000L
        private const val MAX_COVER = 10L * 1024 * 1024
    }
}
