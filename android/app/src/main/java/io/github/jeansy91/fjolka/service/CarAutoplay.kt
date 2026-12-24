package io.github.jeansy91.fjolka.service

/**
 * Starts the music by itself when the phone connects to Android Auto: once per
 * drive, and never against the listener. Every decision goes to `log`, so that
 * a logcat from the car tells what happened. Main thread only.
 */
class CarAutoplay(
    private val clock: () -> Long,
    private val later: (Long, () -> Unit) -> Unit,
    private val car: Car,
    private val player: Playback,
    private val log: (String) -> Unit,
) {
    /** What is around: the connection to the car, other audio and the settings. */
    interface Car {
        /** [PROJECTION] while Android Auto shows on a car; null if unknown. */
        fun connection(): Int?
        fun otherAudio(): Boolean
        fun enabled(): Boolean
        fun setUp(): Boolean
        /** Whether Android Auto is connected to the media service right now. */
        fun autoAttached(): Boolean
    }

    interface Playback {
        /** Playing or about to. */
        val wanted: Boolean
        val hasQueue: Boolean
        fun resume()
        /** Loads and plays the discovery mix, if `allowed` still holds then. */
        fun startFresh(allowed: () -> Boolean)
    }

    private class Drive(val since: Long) {
        /** When the listener first paused; null if not. */
        var pausedAt: Long? = null
        val paused get() = pausedAt != null
        var startedAt: Long? = null
        var waitingForNetwork = false
        var retries = 0
        var retrying = false
    }

    private var drive: Drive? = null
    private var waitingUntil: Long? = null
    private var pausedWhileWaiting = false
    // A pause that outlives its drive: the connection may only have dropped.
    private var carried: Carried? = null

    private class Carried(val pausedAt: Long, val until: Long)

    /** Android Auto connected to the media service. */
    fun connected() {
        val state = car.connection()
        if (drive != null && state != PROJECTION) end(noticed = false)
        if (drive != null) return log("Android Auto connected again: this drive is handled")
        if (waitingUntil != null) return
        log("Android Auto connected, car connection $state")
        waitingUntil = clock() + WAIT_FOR_PROJECTION_MS
        pausedWhileWaiting = false
        poll()
    }

    /** The car connection may have changed. */
    fun connectionChanged() {
        val state = car.connection()
        log("car connection is now $state")
        if (state != PROJECTION) {
            if (drive != null) end(noticed = true)
        } else if (drive == null && (waitingUntil != null || car.autoAttached())) {
            begin()
        }
    }

    /** The listener paused: not again on this drive. */
    fun pausedByListener() {
        if (waitingUntil != null) pausedWhileWaiting = true
        val drive = drive ?: return
        if (!drive.paused) {
            log("paused by the listener: no more starting on this drive")
            drive.pausedAt = clock()
        }
        drive.waitingForNetwork = false
    }

    /** The listener started the music again: the pause is over, also for a later drive. */
    fun playedByListener() {
        if (pausedWhileWaiting || drive?.paused == true || carried != null) log("started by the listener again")
        pausedWhileWaiting = false
        carried = null
        drive?.pausedAt = null
    }

    /** Paused because audio focus was lost or the output went away. */
    fun interrupted(why: String) {
        val drive = drive ?: return
        if (!car.enabled()) return
        // The car disturbs right after connecting, whoever started the music.
        val since = maxOf(drive.since, drive.startedAt ?: drive.since)
        if (drive.paused || drive.retrying || clock() - since >= PROTECT_MS) return log("paused ($why): leaving it")
        if (drive.retries >= MAX_RETRIES) return log("paused ($why) once more: giving up")
        log("paused ($why) right after starting: trying again shortly")
        drive.retrying = true
        later(RETRY_MS) {
            drive.retrying = false
            if (this.drive === drive && mayPlay(drive)) {
                drive.retries++
                log("playing again, try ${drive.retries}")
                player.resume()
            }
        }
    }

    /** Playback failed; only "offline" is worth another try. */
    fun failed(code: String) {
        val drive = drive ?: return
        if (drive.startedAt == null || drive.paused) return
        if (code != "offline") return log("could not play ($code): giving up")
        if (clock() - drive.since >= NETWORK_MS) return log("still no connection to the server: giving up")
        if (drive.waitingForNetwork) return
        log("no connection to the server: waiting")
        drive.waitingForNetwork = true
        later(NETWORK_POLL_MS) { retry(drive) }
    }

    /** A network became available. */
    fun online() {
        drive?.let(::retry)
    }

    private fun retry(drive: Drive) {
        if (this.drive !== drive || !drive.waitingForNetwork) return
        drive.waitingForNetwork = false
        if (clock() - drive.since >= NETWORK_MS) return log("no connection for too long: giving up")
        if (mayPlay(drive)) start(drive)
    }

    private fun poll() {
        val until = waitingUntil ?: return
        when {
            car.connection() == PROJECTION -> begin()
            clock() >= until -> {
                waitingUntil = null
                log("no projection to a car (connection ${car.connection()}): not starting")
            }
            else -> later(POLL_MS, ::poll)
        }
    }

    private fun begin() {
        waitingUntil = null
        val drive = Drive(clock())
        this.drive = drive
        log("projecting to a car")
        val before = carried?.takeIf { clock() < it.until }
        carried = null
        if (before != null) log("the pause from before the connection dropped still holds")
        drive.pausedAt = before?.pausedAt ?: clock().takeIf { pausedWhileWaiting }
        if (mayPlay(drive)) start(drive)
    }

    /** `noticed`: told as it happened, so the drive ended just now. */
    private fun end(noticed: Boolean) {
        log("the drive is over")
        val now = clock()
        val pausedAt = drive?.pausedAt
        drive = null
        carried = when {
            pausedAt == null -> null
            // When it ended is unknown: only a recent pause can be from just now.
            !noticed -> Carried(pausedAt, pausedAt + RESUME_DRIVE_MS)
            // Android Auto may pause by itself while disconnecting.
            now - pausedAt <= DISCONNECT_PAUSE_MS -> null
            else -> Carried(pausedAt, now + RESUME_DRIVE_MS)
        }
    }

    private fun mayPlay(drive: Drive): Boolean {
        val against = when {
            !car.enabled() -> "switched off in the settings"
            !car.setUp() -> "the app is not set up or nobody is signed in"
            drive.paused -> "the listener paused"
            car.connection() != PROJECTION -> "not projecting any more"
            player.wanted -> "playing already"
            car.otherAudio() -> "other audio is playing"
            else -> return true
        }
        log("not starting: $against")
        return false
    }

    private fun start(drive: Drive) {
        drive.startedAt = clock()
        if (player.hasQueue) {
            log("starting where it stopped")
            player.resume()
        } else {
            log("nothing stored: starting the discovery mix")
            player.startFresh { this.drive === drive && !drive.paused && car.connection() == PROJECTION }
        }
    }

    companion object {
        const val TAG = "CarAutoplay"
        const val ANDROID_AUTO = "com.google.android.projection.gearhead"
        const val PROJECTION = 2
        const val WAIT_FOR_PROJECTION_MS = 20_000L
        const val POLL_MS = 1_000L
        const val PROTECT_MS = 60_000L
        const val RETRY_MS = 1_500L
        const val MAX_RETRIES = 3
        const val NETWORK_MS = 120_000L
        const val NETWORK_POLL_MS = 10_000L
        const val RESUME_DRIVE_MS = 5 * 60_000L
        const val DISCONNECT_PAUSE_MS = 10_000L
    }
}
