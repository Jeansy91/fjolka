package io.github.jeansy91.fjolka.update

import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.net.Api
import io.github.jeansy91.fjolka.net.ApiException
import io.github.jeansy91.fjolka.net.ServerAddress
import org.json.JSONObject
import java.io.IOException
import java.util.concurrent.Executor

/**
 * Notices that its server brings a newer app and hands the download to the
 * browser; installing is Android's and the listener's business
 * (docs/android.md, "Updates"). Its methods are for the main thread; the
 * requests run on `worker`.
 */
class AppUpdater(
    private val prefs: Prefs,
    private val api: Api,
    private val config: Config,
    private val worker: Executor,
    private val main: (() -> Unit) -> Unit,
    private val log: (String) -> Unit,
) {
    /** `enabled` is false for debug builds: there is no update for them. */
    data class Config(val enabled: Boolean, val versionCode: Long, val versionName: String, val now: () -> Long)

    enum class Why { OPENED, ASKED }

    /** Told on the main thread when [message] has changed. */
    var onChanged: (() -> Unit)? = null

    @Volatile
    private var status = "current"

    @Volatile
    private var newVersion: String? = null

    // A download link is being asked for.
    private var linking = false

    init {
        if (!config.enabled || prefs.updateNone) {
            status = "off"
        } else {
            val known = known()
            if (known != null) {
                status = "ready"
                newVersion = known.versionName
            } else {
                // E.g. installed meanwhile.
                forget()
            }
        }
    }

    /** The message `app` for the page. */
    fun message(): JSONObject = JSONObject()
        .put("type", "app")
        .put("version", config.versionName)
        // Tells the page this app from the ones that install updates themselves.
        .put("updates", "browser")
        .put("status", status)
        .putOpt("newVersion", newVersion)

    /** The app came to the screen. */
    fun shown() {
        onChanged?.invoke()
        check(Why.OPENED)
    }

    /** Asks the server, after opening only every few hours. */
    fun check(why: Why) {
        if (!config.enabled) return
        worker.execute {
            try {
                look(why)
            } catch (e: Exception) {
                failed(e.javaClass.simpleName)
            }
        }
    }

    /**
     * Asks the server for a short-lived link to the APK and hands it to `open`,
     * which says whether something could show it.
     */
    fun download(open: (String) -> Boolean) {
        val version = newVersion
        if (!config.enabled || linking || version == null) return
        val origin = prefs.origin ?: return
        linking = true
        publish("ready", version)
        worker.execute {
            val url = try {
                link(origin)
            } catch (e: Exception) {
                // Never the message: it could hold the link.
                log("no download link: ${(e as? ApiException)?.let { "HTTP ${it.status}" } ?: e.javaClass.simpleName}")
                null
            }
            main {
                linking = false
                // The server changed while it answered.
                if (prefs.origin != origin) return@main
                if (url == null || !open(url)) publish("failed", version)
            }
        }
    }

    // Only ever an address of the APK on the configured server.
    private fun link(origin: String): String {
        val path = api.post("$PATH/link").getString("url")
        val url = origin + path
        if (!path.startsWith("$PATH/apk?") || !ServerAddress.sameOrigin(url, origin)) throw IOException("unexpected link")
        return url
    }

    private fun look(why: Why) {
        val origin = prefs.origin ?: return
        if (why != Why.ASKED && config.now() - prefs.updateCheckedAt in 0 until CHECK_EVERY_MS) return
        publish("checking", newVersion)
        val release = try {
            Release.from(api.get(PATH)) ?: return failed("the server's answer is unusable")
        } catch (e: ApiException) {
            // Not signed in (yet): the page says hello after that.
            if (e.status == 401) return unchanged()
            if (e.status != 404) return failed("HTTP ${e.status}")
            log("the server has no app")
            forget()
            prefs.updateNone = true
            prefs.updateCheckedAt = config.now()
            return publish("off", null)
        } catch (_: IOException) {
            return failed("no connection")
        } catch (_: org.json.JSONException) {
            return failed("the server's answer is no JSON")
        }
        // The server changed while it answered.
        if (prefs.origin != origin) return publish("current", null)
        prefs.updateNone = false
        prefs.updateCheckedAt = config.now()
        if (release.versionCode <= config.versionCode) {
            log("up to date")
            forget()
            return publish("current", null)
        }
        log("version ${release.versionCode} is there")
        prefs.updateCode = release.versionCode
        prefs.updateName = release.versionName
        publish("ready", release.versionName)
    }

    /** Another server: nothing that the old one said counts. */
    fun discard() {
        prefs.updateNone = false
        prefs.updateCheckedAt = 0
        forget()
        status = if (config.enabled) "current" else "off"
        newVersion = null
    }

    // The newer version the server last offered.
    private fun known(): Release? =
        Release(prefs.updateCode, prefs.updateName).takeIf { it.versionCode > config.versionCode }

    private fun forget() {
        prefs.updateCode = 0
        prefs.updateName = ""
    }

    // What was known before still holds.
    private fun unchanged() {
        val known = known()
        publish(if (known == null) "current" else "ready", known?.versionName)
    }

    private fun failed(why: String) {
        log("failed: $why")
        // A version that is known can still be downloaded.
        if (known() != null) unchanged() else publish("failed", null)
    }

    private fun publish(status: String, version: String?) {
        if (this.status == status && newVersion == version) return
        this.status = status
        newVersion = version
        main { onChanged?.invoke() }
    }

    companion object {
        const val TAG = "Update"
        const val PATH = "/api/app/android"
        const val CHECK_EVERY_MS = 4 * 3_600_000L
    }
}
