package io.github.jeansy91.fjolka.update

import org.json.JSONObject

/** The app the server offers (`GET /api/app/android`). */
data class Release(val versionCode: Long, val versionName: String, val size: Long, val sha256: String) {
    fun json(): JSONObject = JSONObject()
        .put("versionCode", versionCode).put("versionName", versionName).put("size", size).put("sha256", sha256)

    companion object {
        const val MAX_SIZE = 100L * 1024 * 1024

        /** Null unless it is well-formed and of a plausible size. */
        fun from(json: JSONObject): Release? {
            val release = Release(
                json.optLong("versionCode"),
                json.optString("versionName").take(60),
                json.optLong("size"),
                json.optString("sha256").lowercase(),
            )
            val ok = release.versionCode > 0 && release.size in 1..MAX_SIZE && Regex("[0-9a-f]{64}").matches(release.sha256)
            return release.takeIf { ok }
        }
    }
}
