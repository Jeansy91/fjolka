package io.github.jeansy91.fjolka.update

/** When a new version may be fetched and installed. Pure, like the car's rules. */
object UpdateRules {
    /** An installation ends the process: only after some quiet. */
    const val QUIET_MS = 3 * 60_000L

    /** How the phone is being used; times are how long ago, null if never. */
    data class Situation(
        val autoUpdate: Boolean,
        val allowed: Boolean,
        val playing: Boolean,
        val playedAgoMs: Long?,
        val visible: Boolean,
        val hiddenAgoMs: Long?,
        val car: Boolean,
        /** Declined or failed less than a day ago. */
        val heldBack: Boolean,
    )

    /** Why the app may not install by itself now; null if it may. */
    fun againstInstalling(now: Situation): String? = when {
        !now.autoUpdate -> "automatic updates are off"
        !now.allowed -> "Android doesn't allow it yet"
        now.heldBack -> "declined or failed lately"
        now.playing -> "music plays"
        now.playedAgoMs != null && now.playedAgoMs < QUIET_MS -> "music played a moment ago"
        now.visible -> "the app is on the screen"
        now.hiddenAgoMs != null && now.hiddenAgoMs < QUIET_MS -> "the app was on the screen a moment ago"
        now.car -> "connected to a car"
        else -> null
    }

    /** On a network with a data limit only when somebody asked for it. */
    fun mayDownload(asked: Boolean, autoUpdate: Boolean, metered: Boolean): Boolean = asked || (autoUpdate && !metered)
}
