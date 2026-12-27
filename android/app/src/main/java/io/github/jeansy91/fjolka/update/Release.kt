package io.github.jeansy91.fjolka.update

import org.json.JSONObject

/** The app the server offers (`GET /api/app/android`). */
data class Release(val versionCode: Long, val versionName: String) {
    companion object {
        /** Null unless it is well-formed. */
        fun from(json: JSONObject): Release? {
            val release = Release(json.optLong("versionCode"), json.optString("versionName").take(60))
            return release.takeIf { it.versionCode > 0 && it.versionName.isNotEmpty() }
        }
    }
}
