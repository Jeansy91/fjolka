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
    var updateCheckedAt: Long
        get() = store.getLong("updateCheckedAt", 0)
        set(value) = store.edit { putLong("updateCheckedAt", value) }
    /** The newer version the server offers; 0 if none. */
    var updateCode: Long
        get() = store.getLong("updateCode", 0)
        set(value) = store.edit { putLong("updateCode", value) }
    var updateName: String
        get() = store.getString("updateName", "")!!
        set(value) = store.edit { putString("updateName", value) }
    /** The server has no app. */
    var updateNone: Boolean
        get() = store.getBoolean("updateNone", false)
        set(value) = store.edit { putBoolean("updateNone", value) }

    /** See OldUpdater. */
    val oldUpdaterRemoved: Boolean get() = store.getBoolean("oldUpdaterRemoved", false)

    fun removeOldUpdaterSettings() = store.edit {
        listOf("autoUpdate", "updateHoldUntil", "updateAsk").forEach(::remove)
        putBoolean("oldUpdaterRemoved", true)
    }

    // Downloads and offline operation.
    var downloadQuality: String
        get() = store.getString("downloadQuality", "max")!!
        set(value) = store.edit { putString("downloadQuality", value) }
    var wifiOnly: Boolean
        get() = store.getBoolean("wifiOnly", true)
        set(value) = store.edit { putBoolean("wifiOnly", value) }
    var offlineMode: Boolean
        get() = store.getBoolean("offlineMode", false)
        set(value) = store.edit { putBoolean("offlineMode", value) }
    var downloadsSyncedAt: Long
        get() = store.getLong("downloadsSyncedAt", 0)
        set(value) = store.edit { putLong("downloadsSyncedAt", value) }

    /** The ID the server at `origin` said it has; null if it said none. */
    fun serverId(origin: String): String? =
        store.getString("serverId", null)?.takeIf { store.getString("serverIdOrigin", null) == origin }

    fun setServerId(origin: String, id: String) = store.edit {
        putString("serverIdOrigin", origin)
        putString("serverId", id)
    }

    /** What downloads are kept under: the server's ID, or its address if it has none. */
    val serverKey: String? get() = origin?.let { serverId(it) ?: it }

    // The song cache, see SongCache.
    /** Bytes; 0: none. */
    var cacheLimit: Long
        get() = store.getLong("cacheLimit", 2_000_000_000)
        set(value) = store.edit { putLong("cacheLimit", value) }
    var cacheMobile: Boolean
        get() = store.getBoolean("cacheMobile", false)
        set(value) = store.edit { putBoolean("cacheMobile", value) }
    var cachePlaylists: Boolean
        get() = store.getBoolean("cachePlaylists", true)
        set(value) = store.edit { putBoolean("cachePlaylists", value) }

    var themeBackground: String?
        get() = store.getString("themeBackground", null)
        set(value) = store.edit { putString("themeBackground", value) }
    var themeDark: Boolean
        get() = store.getBoolean("themeDark", false)
        set(value) = store.edit { putBoolean("themeDark", value) }
    /** The colour theme, for the launcher icon (see AppIcon); null until the page said one. */
    var themeName: String?
        get() = store.getString("themeName", null)
        set(value) = store.edit { putString("themeName", value) }
}
