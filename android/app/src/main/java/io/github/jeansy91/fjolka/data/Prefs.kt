package io.github.jeansy91.fjolka.data

import android.content.Context
import androidx.core.content.edit

/** The few things the app remembers itself. */
class Prefs(context: Context) {
    private val store = context.getSharedPreferences("fjolka", Context.MODE_PRIVATE)

    /** The server's origin, e.g. "http://192.168.1.10:8090"; null until set up. */
    var origin: String?
        get() = store.getString("origin", null)
        set(value) = store.edit { putString("origin", value) }

    // What the page said last; playback without the page (car) goes by it.
    var userId: Long
        get() = store.getLong("userId", 0)
        set(value) = store.edit { putLong("userId", value) }
    var quality: String
        get() = store.getString("quality", "original")!!
        set(value) = store.edit { putString("quality", value) }
    var transcode: Boolean
        get() = store.getBoolean("transcode", false)
        set(value) = store.edit { putBoolean("transcode", value) }
    var range: Int
        get() = store.getInt("range", 1)
        set(value) = store.edit { putInt("range", value) }

    /** Whether music starts by itself in Android Auto. */
    var carAutoplay: Boolean
        get() = store.getBoolean("carAutoplay", true)
        set(value) = store.edit { putBoolean("carAutoplay", value) }

    // Updates of the app itself, see AppUpdater.
    var autoUpdate: Boolean
        get() = store.getBoolean("autoUpdate", true)
        set(value) = store.edit { putBoolean("autoUpdate", value) }
    var updateCheckedAt: Long
        get() = store.getLong("updateCheckedAt", 0)
        set(value) = store.edit { putLong("updateCheckedAt", value) }
    var updateHoldUntil: Long
        get() = store.getLong("updateHoldUntil", 0)
        set(value) = store.edit { putLong("updateHoldUntil", value) }
    /** Android wants to ask before installing. */
    var updateAsk: Boolean
        get() = store.getBoolean("updateAsk", false)
        set(value) = store.edit { putBoolean("updateAsk", value) }
    /** The server has no app. */
    var updateNone: Boolean
        get() = store.getBoolean("updateNone", false)
        set(value) = store.edit { putBoolean("updateNone", value) }

    var themeBackground: String?
        get() = store.getString("themeBackground", null)
        set(value) = store.edit { putString("themeBackground", value) }
    var themeDark: Boolean
        get() = store.getBoolean("themeDark", false)
        set(value) = store.edit { putBoolean("themeDark", value) }
}
