package io.github.jeansy91.fjolka.offline

import android.os.Handler
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.Executor

/**
 * Whether the server is there (docs/android.md, "Offline"): no network, no
 * answer to the health check, or "Offline mode". Nothing here blocks; the
 * check runs on `worker`, listeners are told on the main thread.
 */
class Reach(
    private val network: () -> Boolean,
    /** Blocking: asks the server's health check, within a few seconds. */
    private val probe: () -> Boolean,
    private val forced: () -> Boolean,
    private val worker: Executor,
    private val main: Handler,
) {
    /** The last check got no answer. */
    @Volatile
    private var down = false

    /** A request failed and the check for it hasn't answered yet. */
    @Volatile
    private var suspect = false

    private var checking = false
    private var again = false

    @Volatile
    var offline = forced() || !network()
        private set

    /** Not worth a request: offline, or about to be found out. */
    val unreachable: Boolean get() = offline || suspect

    private val listeners = CopyOnWriteArrayList<(Boolean) -> Unit>()

    fun listen(listener: (Boolean) -> Unit) {
        listeners.add(listener)
    }

    fun unlisten(listener: (Boolean) -> Unit) {
        listeners.remove(listener)
    }

    /** Look again. */
    fun check() {
        if (forced() || !network()) {
            // Once that is over, only an answer of the server counts.
            down = true
            suspect = false
            return update()
        }
        synchronized(this) {
            // Something changed while a check is under way: once more after it.
            if (checking) {
                again = true
                return
            }
            checking = true
        }
        worker.execute {
            do {
                down = !probe()
                suspect = false
                update()
            } while (synchronized(this) { again.also { again = false; checking = it } })
        }
    }

    /** A request got no answer. */
    fun failed() {
        suspect = true
        check()
    }

    /** The page itself couldn't be loaded: offline until a later check says otherwise. */
    fun lost() {
        down = true
        update()
    }

    private var active: () -> Boolean = { false }
    private val tick = object : Runnable {
        override fun run() {
            if (!active()) return
            check()
            main.postDelayed(this, EVERY_MS)
        }
    }

    /** Looks every 30 seconds for as long as `active` holds. */
    fun watch(active: () -> Boolean) {
        this.active = active
        main.removeCallbacks(tick)
        if (active()) main.postDelayed(tick, EVERY_MS)
    }

    private fun update() {
        val now = synchronized(this) {
            val now = forced() || !network() || down
            if (now == offline) return
            offline = now
            now
        }
        main.post { listeners.forEach { it(now) } }
    }

    companion object {
        const val EVERY_MS = 30_000L
    }
}
