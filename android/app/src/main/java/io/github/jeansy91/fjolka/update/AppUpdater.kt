package io.github.jeansy91.fjolka.update

import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.net.Api
import io.github.jeansy91.fjolka.net.ApiException
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.util.concurrent.Executor

/**
 * Keeps the app as new as the one its server brings (docs/android.md,
 * "Updates"). Its methods are for the main thread; the work happens on `worker`.
 */
class AppUpdater(
    private val prefs: Prefs,
    private val api: Api,
    private val store: UpdateStore,
    private val phone: Phone,
    private val config: Config,
    private val worker: Executor,
    private val main: (() -> Unit) -> Unit,
    /** Plans another [installIfQuiet]. */
    private val later: () -> Unit,
    private val log: (String) -> Unit,
) {
    /** `enabled` is false for debug builds: they are never updated. */
    data class Config(val enabled: Boolean, val versionCode: Long, val versionName: String, val now: () -> Long)

    interface Phone {
        /** Whether Android lets Fjolka install apps. */
        fun allowed(): Boolean
        fun metered(): Boolean
        fun situation(autoUpdate: Boolean, heldBack: Boolean): UpdateRules.Situation
        fun visible(): Boolean

        /** Package name and version code of an APK file; null if it is none. */
        fun inspect(apk: File): Pair<String, Long>?
        val packageName: String

        /** Writes the file into an installation; returns how to commit it. `ask`: always with Android's question. */
        fun prepare(apk: File, ask: Boolean): () -> Unit

        /** Keep what must survive the end of the process; `done` on the main thread. */
        fun secure(done: () -> Unit)
    }

    enum class Why { OPENED, JOB, ASKED }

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
            .put("autoUpdate", prefs.autoUpdate)
            .put("allowed", phone.allowed())
            .put("status", status)
            .putOpt("newVersion", newVersion)
            .putOpt("progress", progress?.let { JSONObject().put("loaded", it.loaded).put("size", it.size) })
    }

    fun setAutoUpdate(on: Boolean) {
        prefs.autoUpdate = on
        onChanged?.invoke()
        if (on) check(Why.OPENED)
    }

    /** The app came to the screen. */
    fun shown() {
        onChanged?.invoke()
        // Android wanted to ask while nobody was there. Not over running music.
        if (config.enabled && prefs.updateAsk && !heldBack() && !phone.situation(prefs.autoUpdate, false).playing) {
            install(asked = false, ask = true)
        } else {
            check(Why.OPENED)
        }
    }

    /** Asks the server, and fetches what is newer if the network allows. */
    fun check(why: Why, done: () -> Unit = {}) {
        if (!config.enabled) return done()
        val autoUpdate = prefs.autoUpdate
        worker.execute {
            try {
                look(why, autoUpdate)
            } catch (e: Exception) {
                // E.g. no space left: never worth a crash.
                failed(e.javaClass.simpleName)
            } finally {
                main(done)
            }
        }
    }

    private fun look(why: Why, autoUpdate: Boolean) {
        val origin = prefs.origin ?: return
        val known = store.release(origin)
        val wanted = known != null && !store.downloaded(known) &&
            UpdateRules.mayDownload(false, autoUpdate, phone.metered())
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
            prefs.updateAsk = false
            return publish("current", null)
        }
        log("version ${release.versionCode} is there")
        store.note(origin, release)
        if (!store.downloaded(release) && UpdateRules.mayDownload(why == Why.ASKED, autoUpdate, phone.metered())) {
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

    /** Installs without being asked, if nothing speaks against it. */
    fun installIfQuiet(done: () -> Unit = {}) {
        val against = when {
            !config.enabled -> "debug build"
            newVersion == null -> return done()
            // Android will ask; that waits for the app to be opened.
            prefs.updateAsk -> "waiting to ask"
            else -> null
        }
        if (against != null) {
            log("not installing: $against")
            return done()
        }
        val rule = UpdateRules.againstInstalling(situation())
        if (rule != null) {
            log("not installing: ${rule.why}")
            done()
            return again(rule)
        }
        install(asked = false, ask = false, automatic = true, done = done)
    }

    /** Installs the newer version now. */
    fun install(asked: Boolean = true, ask: Boolean = false, automatic: Boolean = false, done: () -> Unit = {}) {
        if (!config.enabled || installing) return done()
        installing = true
        val autoUpdate = prefs.autoUpdate
        fun end() {
            installing = false
            done()
        }
        worker.execute {
            val commit = try {
                prepare(asked, autoUpdate, ask)
            } catch (e: Exception) {
                failed(e.javaClass.simpleName)
                null
            }
            main {
                if (commit == null) return@main end()
                phone.secure {
                    // Once more: writing took a while.
                    val against = if (automatic) UpdateRules.againstInstalling(situation()) else null
                    if (against != null) {
                        log("not installing after all: ${against.why}")
                        end()
                        again(against)
                        return@secure
                    }
                    try {
                        log("installing")
                        commit()
                        done()
                    } catch (e: Exception) {
                        broken("commit: ${e.javaClass.simpleName}")
                        end()
                    }
                }
            }
        }
    }

    // Only after `done`, and posted behind it: planning the job that still runs would stop it.
    private fun again(against: UpdateRules.Against) {
        if (against.again) main(later)
    }

    // Everything up to the commit; null if there is nothing to install.
    private fun prepare(asked: Boolean, autoUpdate: Boolean, ask: Boolean): (() -> Unit)? {
        val origin = prefs.origin ?: return null
        val release = store.release(origin)?.takeIf { it.versionCode > config.versionCode }
        if (release == null) {
            look(Why.ASKED, autoUpdate)
            val found = store.release(origin) ?: return null
            return if (found.versionCode > config.versionCode) prepare(origin, found, asked, autoUpdate, ask) else null
        }
        return prepare(origin, release, asked, autoUpdate, ask)
    }

    private fun prepare(origin: String, release: Release, asked: Boolean, autoUpdate: Boolean, ask: Boolean): (() -> Unit)? {
        if (!store.verify(release)) {
            if (!UpdateRules.mayDownload(asked, autoUpdate, phone.metered()) || !fetch(origin, release)) return null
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
            phone.prepare(store.apk, ask)
        } catch (e: Exception) {
            broken("preparing: ${e.javaClass.simpleName}")
            null
        }
    }

    /** Android wants the user's consent. True: show its dialog now. */
    fun needsUser(): Boolean {
        installing = false
        val show = phone.visible()
        prefs.updateAsk = !show
        log(if (show) "Android asks" else "Android wants to ask: at the next opening")
        return show
    }

    /** How an installation ended, if the process is still there to hear it. */
    fun finished(success: Boolean, declined: Boolean) {
        installing = false
        prefs.updateAsk = false
        when {
            success -> log("installed")
            declined -> {
                log("declined")
                holdBack()
            }
            else -> broken("Android refused the installation")
        }
    }

    /** Another server: nothing of the old one's app is kept. */
    fun discard() {
        prefs.updateNone = false
        prefs.updateAsk = false
        prefs.updateCheckedAt = 0
        prefs.updateHoldUntil = 0
        status = if (config.enabled) "current" else "off"
        newVersion = null
        progress = null
        worker.execute { store.clear() }
    }

    /** Whether a downloaded version waits for a quiet moment. */
    fun waiting(): Boolean = config.enabled && newVersion != null && prefs.autoUpdate && phone.allowed()

    private fun situation() = phone.situation(prefs.autoUpdate, heldBack())

    private fun heldBack() = config.now() < prefs.updateHoldUntil

    private fun holdBack() {
        prefs.updateHoldUntil = config.now() + HOLD_MS
    }

    private fun failed(why: String) {
        log("failed: $why")
        val release = prefs.origin?.let(store::release)
        // What is there already can still be installed.
        if (release != null && release.versionCode > config.versionCode && store.downloaded(release)) {
            publish("ready", release.versionName)
        } else {
            publish("failed", null)
        }
    }

    // A failure of the installation itself: not again today.
    private fun broken(why: String) {
        log("failed: $why")
        holdBack()
        publish("failed", null)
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
        const val HOLD_MS = 24 * 3_600_000L
        const val PROGRESS_EVERY_MS = 500L
        private val DOWNLOAD_ERRORS = setOf("larger than announced", "cut off", "wrong checksum")
    }
}
