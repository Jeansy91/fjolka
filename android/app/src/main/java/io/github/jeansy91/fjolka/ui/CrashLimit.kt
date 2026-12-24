package io.github.jeansy91.fjolka.ui

/** A page whose renderer keeps crashing must not be restarted forever. */
class CrashLimit(private val restarts: Int = 2, private val withinMs: Long = 60_000) {
    private val recent = ArrayDeque<Long>()

    /** Counts a crash at `now`; false once there were too many lately. */
    fun mayRestart(now: Long): Boolean {
        while (recent.isNotEmpty() && now - recent.first() >= withinMs) recent.removeFirst()
        if (recent.size >= restarts) return false
        recent.addLast(now)
        return true
    }
}
