package io.github.jeansy91.fjolka.downloads

/**
 * What is coming in right now: the songs in transfer, how much of them is there
 * and how fast it goes. `now` is a clock in milliseconds that never goes back.
 * Any thread.
 */
class Meter(private val now: () -> Long) {
    /** `bytes` of the songs in transfer; `speed` in bytes per second. */
    data class Snapshot(val active: Int, val bytes: Long, val speed: Long)

    /** One song on its way. */
    inner class Transfer internal constructor(internal var loaded: Long) {
        /** `count` more bytes were received. */
        fun add(count: Int) = synchronized(this@Meter) {
            loaded += count
            val time = now()
            val last = received.lastOrNull()
            if (last != null && time - last.at < SLICE_MS) last.bytes += count else received.addLast(Slice(time, count.toLong()))
            forget(time)
        }

        /** Over, however it went. */
        fun end(): Unit = synchronized(this@Meter) { running.remove(this) }
    }

    private class Slice(val at: Long, var bytes: Long)

    private val running = HashSet<Transfer>()
    // What was received lately, also of songs that are done: their end changes nothing about the speed.
    private val received = ArrayDeque<Slice>()
    private var since = 0L

    /** A song's answer delivers; `present` bytes of it were there before and don't count for the speed. */
    @Synchronized
    fun begin(present: Long = 0): Transfer {
        val time = now()
        forget(time)
        if (running.isEmpty() && received.isEmpty()) since = time
        return Transfer(present).also { running.add(it) }
    }

    @Synchronized
    fun snapshot(): Snapshot {
        val time = now()
        forget(time)
        // Not under a second: the first bytes would look like a burst.
        val span = (time - since).coerceIn(1000L, WINDOW_MS)
        return Snapshot(running.size, running.sumOf { it.loaded }, received.sumOf { it.bytes } * 1000 / span)
    }

    private fun forget(time: Long) {
        while (received.isNotEmpty() && time - received.first().at >= WINDOW_MS) received.removeFirst()
    }

    private companion object {
        const val WINDOW_MS = 10_000L
        const val SLICE_MS = 250L
    }
}
