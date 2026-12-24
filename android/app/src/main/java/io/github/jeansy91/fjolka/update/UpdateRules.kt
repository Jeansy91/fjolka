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

    /** `again`: it passes without any event to say so, so another try has to be planned. */
    enum class Against(val why: String, val again: Boolean = false) {
        OFF("automatic updates are off"),
        NOT_ALLOWED("Android doesn't allow it yet"),
        HELD_BACK("declined or failed lately"),
        PLAYING("music plays"),
        PLAYED("music played a moment ago", again = true),
        VISIBLE("the app is on the screen"),
        SHOWN("the app was on the screen a moment ago", again = true),
        CAR("connected to a car", again = true),
    }

    /** Why the app may not install by itself now; null if it may. */
    fun againstInstalling(now: Situation): Against? = when {
        !now.autoUpdate -> Against.OFF
        !now.allowed -> Against.NOT_ALLOWED
        now.heldBack -> Against.HELD_BACK
        now.playing -> Against.PLAYING
        now.playedAgoMs != null && now.playedAgoMs < QUIET_MS -> Against.PLAYED
        now.visible -> Against.VISIBLE
        now.hiddenAgoMs != null && now.hiddenAgoMs < QUIET_MS -> Against.SHOWN
        now.car -> Against.CAR
        else -> null
    }

    /** On a network with a data limit only when somebody asked for it. */
    fun mayDownload(asked: Boolean, autoUpdate: Boolean, metered: Boolean): Boolean = asked || (autoUpdate && !metered)
}
