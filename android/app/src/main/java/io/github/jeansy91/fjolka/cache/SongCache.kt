package io.github.jeansy91.fjolka.cache

import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.downloads.AudioCheck
import io.github.jeansy91.fjolka.downloads.SongRow
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.security.MessageDigest
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit

/**
 * Whole songs that were streamed or loaded ahead, within the space the listener
 * gives them. Separate from the downloads. The directory is the index, a file's
 * age says when it was last used. Thread-safe.
 */
class SongCache(
    private val dir: File,
    private val prefs: Prefs,
    private val free: () -> Long,
    private val check: AudioCheck,
    private val now: () -> Long = System::currentTimeMillis,
) {
    /** A song on its way in; only one per key. */
    inner class Writer internal constructor(val key: String, val part: File) {
        /** Cleared away meanwhile: what is written counts no more. */
        val stale: Boolean get() = synchronized(this@SongCache) { writers[key] !== this }
    }

    private class Stored(val size: Long, var used: Long)

    private val files = HashMap<String, Stored>()
    private val pins = HashMap<String, Int>()
    private val writers = HashMap<String, Writer>()
    // What the prefetcher is after, in the order of priority: the queue, then the lists.
    private var queue = emptyList<String>()
    private var lists = emptyList<String>()
    private var rank = emptyMap<String, Int>()
    private val finisher = Executors.newSingleThreadExecutor()

    /** Told, on any thread, when what is stored changed. */
    val listeners = CopyOnWriteArrayList<() -> Unit>()

    init {
        dir.listFiles()?.forEach {
            when {
                it.name == WANTED -> Unit
                it.name.endsWith(".part") -> it.delete()
                else -> files[it.name] = Stored(it.length(), it.lastModified())
            }
        }
        try {
            val saved = JSONObject(File(dir, WANTED).readText())
            fun list(name: String) = saved.getJSONArray(name).let { a -> List(a.length()) { a.getString(it) } }
            queue = list("queue")
            lists = list("lists")
            ranks()
        } catch (_: Exception) {
            // Nothing is wanted until the prefetcher says so.
        }
        trim()
    }

    val limit: Long get() = prefs.cacheLimit

    val bytes: Long @Synchronized get() = files.values.sumOf { it.size }

    val count: Int @Synchronized get() = files.size

    @Synchronized
    fun has(key: String): Boolean {
        if (key !in files) return false
        if (File(dir, key).isFile) return true
        files.remove(key)
        changed()
        return false
    }

    @Synchronized
    fun size(key: String): Long = files[key]?.size ?: 0

    @Synchronized
    fun writing(key: String): Boolean = key in writers

    /** The file of a song, kept from eviction until [release]. */
    @Synchronized
    fun open(key: String): File? {
        if (!has(key)) return null
        pins.merge(key, 1, Int::plus)
        val file = File(dir, key)
        files.getValue(key).used = now()
        file.setLastModified(now())
        return file
    }

    fun release(key: String) {
        val trimmed = synchronized(this) {
            val left = (pins[key] ?: return) - 1
            if (left > 0) pins[key] = left else pins.remove(key)
            val before = files.size
            if (left <= 0) trim()
            files.size != before
        }
        if (trimmed) changed()
    }

    /** Null if the song is there, on its way, or nothing is to be stored. */
    @Synchronized
    fun begin(key: String): Writer? {
        if (limit <= 0 || key in writers || has(key) || !(dir.isDirectory || dir.mkdirs())) return null
        return Writer(key, File(dir, "$key.${System.nanoTime()}.part")).also { writers[key] = it }
    }

    /** Whether a song of this size could be stored. */
    @Synchronized
    fun fits(key: String, size: Long): Boolean = victims(key, size, written = false) != null

    /** Whether there is too little space to go on writing. */
    fun full(): Boolean = free() < RESERVE

    /** Downloads come first: gives up songs until `bytes` are free, or nothing is left to give. */
    fun makeRoom(bytes: Long) {
        val deleted = synchronized(this) {
            var any = false
            for (name in evictable()) {
                if (free() >= bytes) break
                delete(name)
                any = true
            }
            any
        }
        if (deleted) changed()
    }

    /** The part is complete: stores it, if there is room for it. */
    fun commit(writer: Writer): Boolean {
        val stored = synchronized(this) {
            if (writers[writer.key] !== writer) {
                writer.part.delete()
                return false
            }
            writers.remove(writer.key)
            val size = writer.part.length()
            val out = if (size > 0 && limit > 0) victims(writer.key, size, written = true) else null
            out?.forEach(::delete)
            val file = File(dir, writer.key)
            val done = out != null && writer.part.renameTo(file)
            if (done) {
                file.setLastModified(now())
                files[writer.key] = Stored(size, now())
            } else {
                writer.part.delete()
            }
            done
        }
        changed()
        return stored
    }

    /**
     * For the player's copy: stores it off its thread. `verify`: the stream told
     * no length, so only the audio says whether it is all there.
     */
    fun finish(writer: Writer, verify: Boolean) {
        finisher.execute {
            try {
                // The key ends with the song's length.
                val wanted = writer.key.substringAfterLast('-').toLong()
                val duration = if (verify) check.durationMs(writer.part) else null
                if (verify && (duration == null || duration < wanted * 0.9)) return@execute abort(writer)
                FileOutputStream(writer.part, true).use { it.fd.sync() }
                commit(writer)
            } catch (_: IOException) {
                abort(writer)
            }
        }
    }

    fun abort(writer: Writer) {
        synchronized(this) {
            writer.part.delete()
            if (writers[writer.key] !== writer) return
            writers.remove(writer.key)
        }
        changed()
    }

    /** The file doesn't play. */
    fun broken(key: String) {
        synchronized(this) { delete(key) }
        changed()
    }

    fun clear() {
        synchronized(this) { wipe() }
        changed()
    }

    fun setLimit(bytes: Long) {
        synchronized(this) {
            prefs.cacheLimit = bytes
            trim()
        }
        changed()
    }

    /** What the prefetcher is after; null leaves that part as it is. */
    @Synchronized
    fun want(queue: List<String>? = null, lists: List<String>? = null) {
        if ((queue == null || queue == this.queue) && (lists == null || lists == this.lists)) return
        queue?.let { this.queue = it }
        lists?.let { this.lists = it }
        ranks()
        try {
            dir.mkdirs()
            File(dir, WANTED).writeText(
                JSONObject().put("queue", JSONArray(this.queue)).put("lists", JSONArray(this.lists)).toString(),
            )
        } catch (_: IOException) {
            // Only a restart would miss it.
        }
    }

    /** For tests: wait for what is being stored. */
    fun drain() {
        finisher.submit {}.get()
    }

    fun close() {
        finisher.shutdown()
        finisher.awaitTermination(5, TimeUnit.SECONDS)
    }

    private fun ranks() {
        rank = (queue + lists).distinct().withIndex().associate { it.value to it.index }
    }

    /**
     * What has to go for `size` bytes of `key`; null if they can't be stored.
     * Songs nobody is after go first, the longest unused of them first, then
     * wanted ones of lower priority than `key`: so nothing is loaded in circles.
     */
    private fun victims(key: String, size: Long, written: Boolean): List<String>? {
        if (size > limit) return null
        var need = maxOf(files.values.sumOf { it.size } + size - limit, RESERVE + (if (written) 0 else size) - free())
        if (need <= 0) return emptyList()
        val out = mutableListOf<String>()
        for (name in evictable(above = rank[key] ?: -1).filter { it != key }) {
            out.add(name)
            need -= files.getValue(name).size
            if (need <= 0) return out
        }
        return null
    }

    // Down to the limit; what is being played stays until it is released.
    private fun trim() {
        if (limit <= 0) {
            if (files.isNotEmpty() || writers.isNotEmpty()) wipe()
            return
        }
        var total = files.values.sumOf { it.size }
        if (total <= limit) return
        for (name in evictable()) {
            if (total <= limit) break
            total -= files.getValue(name).size
            delete(name)
        }
    }

    // In the order they go: unwanted ones, the longest unused first, then wanted
    // ones of a priority below `above`, the lowest first. Never what is open.
    private fun evictable(above: Int = -1): List<String> {
        val closed = files.keys.filter { it !in pins }
        return closed.filter { it !in rank }.sortedBy { files.getValue(it).used } +
            closed.filter { (rank[it] ?: -1) > above }.sortedByDescending { rank.getValue(it) }
    }

    private fun delete(key: String) {
        files.remove(key)
        File(dir, key).delete()
    }

    // Unlinking an open file is fine: who reads it goes on.
    private fun wipe() {
        writers.clear()
        files.clear()
        dir.listFiles()?.forEach { it.delete() }
        queue = emptyList()
        lists = emptyList()
        ranks()
    }

    private fun changed() = listeners.forEach { it() }

    companion object {
        /** Left free: more than downloads need, so room made for them isn't filled again. */
        const val RESERVE = 1_000_000_000L

        private const val WANTED = "wanted"

        /**
         * Names the stream of a song: the server, the song's file and what was
         * asked for. It is the file's name too.
         */
        fun key(server: String, track: Track, url: String): String {
            val variant = url.substringAfter('?', "original")
            val hash = MessageDigest.getInstance("SHA-256")
                .digest("$server\n${track.id}\n${SongRow.signature(track)}\n$variant".toByteArray())
                .take(12).joinToString("") { "%02x".format(it) }
            return "${track.id}-$hash-${track.durationMs}"
        }
    }
}
