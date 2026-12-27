package io.github.jeansy91.fjolka.update

import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.net.Api
import io.github.jeansy91.fjolka.net.ApiException
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.util.concurrent.Executor

/**
 * Looks for the app the server brings and installs it when the listener says so
 * (docs/android.md, "Updates"). Its methods are for the main thread; the work
 * happens on `worker`.
 */
class AppUpdater(
    private val prefs: Prefs,
    private val api: Api,
    private val store: UpdateStore,
    private val phone: Phone,
    private val config: Config,
    private val worker: Executor,
    private val main: (() -> Unit) -> Unit,
    private val log: (String) -> Unit,
) {
    /** `enabled` is false for debug builds: they get no updates. */
    data class Config(val enabled: Boolean, val versionCode: Long, val versionName: String, val now: () -> Long)

    interface Phone {
        /** Whether Android lets Fjolka install apps. */
        fun allowed(): Boolean
        fun metered(): Boolean
        fun visible(): Boolean

        /** Package name and version code of an APK file; null if it is none. */
        fun inspect(apk: File): Pair<String, Long>?
        val packageName: String

        /** Writes the file into an installation; returns how to commit it. Android asks before it installs. */
        fun prepare(apk: File): () -> Unit

        /** Keep what must survive the end of the process; `done` on the main thread. */
        fun secure(done: () -> Unit)
    }

    enum class Why { OPENED, ASKED }

    /** Told on the main thread when [message] has changed. */
    var onChanged: (() -> Unit)? = null

    @Volatile
    private var status = "current"

    @Volatile
    private var newVersion: String? = null

    private data class Progress(val loaded: Long, val size: Long)

    // Of the running download.
    @Volatile
    private var progress: Progress? = null

    // An installation is being prepared or waits for Android.
    private var installing = false

    init {
        if (!config.enabled || prefs.updateNone) {
            status = "off"
        } else {
            val release = prefs.origin?.let(store::release)
            if (release != null && release.versionCode > config.versionCode) {
                ready(release)
            } else {
                // Installed meanwhile, or of another server.
                worker.execute { store.clear() }
            }
        }
    }

    /** The message `app` for the page. */
    fun message(): JSONObject {
        val status = status
        val progress = progress?.takeIf { status == "downloading" }
        return JSONObject()
            .put("type", "app")
            .put("version", config.versionName)
            .put("updates", "tap")
            // The app can look for Chromecasts when the page asks, see CastSearch.
            .put("castSearch", true)
            .put("allowed", phone.allowed())
            .put("status", status)
            .putOpt("newVersion", newVersion)
            .putOpt("progress", progress?.let { JSONObject().put("loaded", it.loaded).put("size", it.size) })
    }

    /** The app came to the screen. */
    fun shown() {
        onChanged?.invoke()
        check(Why.OPENED)
    }

    /** Asks the server, and fetches what is newer if the network allows. */
    fun check(why: Why) {
        if (!config.enabled) return
        worker.execute {
            try {
                look(why)
            } catch (e: Exception) {
                // E.g. no space left: never worth a crash.
                failed(e.javaClass.simpleName)
            }
        }
    }

    private fun look(why: Why) {
        val origin = prefs.origin ?: return
        val known = store.release(origin)
        // In advance only without a data limit.
        val wanted = known != null && !store.downloaded(known) && !phone.metered()
        if (why != Why.ASKED && !wanted && config.now() - prefs.updateCheckedAt in 0 until CHECK_EVERY_MS) return
        publish("checking", newVersion)
        val release = try {
            Release.from(api.get(PATH)) ?: return failed("the server's answer is unusable")
        } catch (e: ApiException) {
            if (e.status == 401) {
                // Not signed in (yet): the page says hello after that.
                log("not signed in")
                return if (known != null && known.versionCode > config.versionCode) publish("ready", known.versionName) else publish("current", null)
            }
            if (e.status != 404) return failed("HTTP ${e.status}")
            log("the server has no app")
            store.clear()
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
            store.clear()
            return publish("current", null)
        }
        log("version ${release.versionCode} is there")
        store.note(origin, release)
        if (!store.downloaded(release) && (why == Why.ASKED || !phone.metered())) {
            if (!fetch(origin, release)) return
            if (prefs.origin != origin) return publish("current", null)
        }
        publish("ready", release.versionName)
    }

    private fun fetch(origin: String, release: Release): Boolean {
        progress = Progress(0, release.size)
        publish("downloading", release.versionName)
        var told = config.now()
        return try {
            store.download(api.http, "$origin$PATH/apk", release) { loaded ->
                progress = Progress(loaded, release.size)
                val now = config.now()
                if (now - told !in 0 until PROGRESS_EVERY_MS) {
                    told = now
                    main { onChanged?.invoke() }
                }
            }
            log("downloaded")
            true
        } catch (e: IOException) {
            failed("download: ${e.message.takeIf { it in DOWNLOAD_ERRORS } ?: e.javaClass.simpleName}")
            false
        }
    }

    /**
     * The listener tapped "install": installs the newer version, downloading it
     * first if need be. `allow` leads to Android's setting instead, as long as
     * Android doesn't let Fjolka install apps.
     */
    fun install(allow: () -> Unit) {
        if (!config.enabled || installing) return
        if (!phone.allowed()) return allow()
        installing = true
        worker.execute {
            val commit = try {
                prepare()
            } catch (e: Exception) {
                failed(e.javaClass.simpleName)
                null
            }
            main {
                if (commit == null) {
                    installing = false
                    return@main
                }
                phone.secure {
                    try {
                        log("installing")
                        commit()
                    } catch (e: Exception) {
                        broken("commit: ${e.javaClass.simpleName}")
                        installing = false
                    }
                }
            }
        }
    }

    // Everything up to the commit; null if there is nothing to install.
    private fun prepare(): (() -> Unit)? {
        val origin = prefs.origin ?: return null
        val release = store.release(origin)?.takeIf { it.versionCode > config.versionCode }
        if (release == null) {
            look(Why.ASKED)
            val found = store.release(origin) ?: return null
            return if (found.versionCode > config.versionCode) prepare(origin, found) else null
        }
        return prepare(origin, release)
    }

    private fun prepare(origin: String, release: Release): (() -> Unit)? {
        if (!store.verify(release)) {
            if (!fetch(origin, release)) return null
            publish("ready", release.versionName)
        }
        val inside = phone.inspect(store.apk)
        if (inside == null || inside.first != phone.packageName || inside.second != release.versionCode ||
            inside.second <= config.versionCode
        ) {
            store.apk.delete()
            broken("the file is not the announced version of this app")
            return null
        }
        return try {
            phone.prepare(store.apk)
        } catch (e: Exception) {
            broken("preparing: ${e.javaClass.simpleName}")
            null
        }
    }

    /**
     * Android asks the user. True: show its dialog now. It can't be shown once
     * the app is off the screen; then it takes another tap.
     */
    fun needsUser(): Boolean {
        installing = false
        val show = phone.visible()
        log(if (show) "Android asks" else "not on the screen to be asked")
        return show
    }

    /** How an installation ended, if the process is still there to hear it. */
    fun finished(success: Boolean, declined: Boolean) {
        installing = false
        when {
            success -> log("installed")
            // Nothing to say: the version stays there to be installed.
            declined -> log("declined")
            else -> broken("Android refused the installation")
        }
    }

    /** Another server: nothing of the old one's app is kept. */
    fun discard() {
        prefs.updateNone = false
        prefs.updateCheckedAt = 0
        status = if (config.enabled) "current" else "off"
        newVersion = null
        progress = null
        worker.execute { store.clear() }
    }

    private fun failed(why: String) {
        log("failed: $why")
        val release = prefs.origin?.let(store::release)?.takeIf { it.versionCode > config.versionCode }
        // What is there already can still be installed; else the version stays named, to try again.
        publish(if (release != null && store.downloaded(release)) "ready" else "failed", release?.versionName)
    }

    // A failure of the installation itself.
    private fun broken(why: String) {
        log("failed: $why")
        publish("failed", newVersion)
    }

    private fun ready(release: Release) {
        status = "ready"
        newVersion = release.versionName
        progress = null
    }

    private fun publish(status: String, version: String?) {
        if (status != "downloading") progress = null
        if (this.status == status && newVersion == version) return
        this.status = status
        newVersion = version
        main { onChanged?.invoke() }
    }

    companion object {
        const val TAG = "Update"
        const val PATH = "/api/app/android"
        const val CHECK_EVERY_MS = 4 * 3_600_000L
        const val PROGRESS_EVERY_MS = 500L
        private val DOWNLOAD_ERRORS = setOf("larger than announced", "cut off", "wrong checksum")
    }
}
