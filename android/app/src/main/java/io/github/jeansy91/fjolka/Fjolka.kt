package io.github.jeansy91.fjolka

import android.content.BroadcastReceiver
import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.util.Log
import androidx.media3.exoplayer.ExoPlayer
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.net.Api
import io.github.jeansy91.fjolka.net.ApiException
import io.github.jeansy91.fjolka.net.ServerHttp
import io.github.jeansy91.fjolka.player.PlaybackStore
import io.github.jeansy91.fjolka.player.PlayerController
import io.github.jeansy91.fjolka.player.PlayerFactory
import io.github.jeansy91.fjolka.player.ReportOutbox
import io.github.jeansy91.fjolka.service.BrowseTree
import io.github.jeansy91.fjolka.service.CarAutoplay
import io.github.jeansy91.fjolka.service.CarEnvironment
import io.github.jeansy91.fjolka.update.AppUpdater
import io.github.jeansy91.fjolka.update.SystemPhone
import io.github.jeansy91.fjolka.update.UpdateJob
import io.github.jeansy91.fjolka.update.UpdateStore
import java.io.File
import java.io.IOException
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * What the whole process shares. Activity, service and cover provider each may
 * be the first to run, so everything is made on first use.
 */
object Fjolka {
    val io: ExecutorService = Executors.newFixedThreadPool(3)

    /** Replaced by tests. */
    var playerFactory: (Context, ServerHttp) -> ExoPlayer = PlayerFactory::create
    var clock: () -> Long = SystemClock::elapsedRealtime

    /** Replaced by tests. */
    var carConnection: (Context) -> Int? = CarEnvironment::connection
    var otherAudio: (Context) -> Boolean = CarEnvironment::otherAudio

    /** Set by the service: whether Android Auto is connected to it. */
    var autoAttached: () -> Boolean = { false }

    /** Debug builds never update themselves. Replaced by tests. */
    var updates = !BuildConfig.DEBUG

    private var updater: AppUpdater? = null
    private var http: ServerHttp? = null
    private var autoplay: CarAutoplay? = null
    private var carReceiver: BroadcastReceiver? = null
    private var controller: PlayerController? = null
    private var network: ConnectivityManager.NetworkCallback? = null
    private val main by lazy { Handler(Looper.getMainLooper()) }

    @Synchronized
    fun http(context: Context): ServerHttp = http ?: run {
        val prefs = Prefs(context.applicationContext)
        ServerHttp({ prefs.origin }).also { http = it }
    }

    fun api(context: Context): Api {
        val prefs = Prefs(context.applicationContext)
        return Api({ prefs.origin }, http(context))
    }

    /** Main thread only. */
    fun controller(context: Context): PlayerController = controller ?: run {
        val app = context.applicationContext
        val prefs = Prefs(app)
        val api = api(app)
        val outbox = ReportOutbox(File(app.filesDir, "reports.json"), prefs, api)
        val created = PlayerController(
            playerFactory(app, http(app)), prefs, api, io,
            PlaybackStore(File(app.filesDir, "playback.json")), outbox, clock,
        )
        controller = created
        // Reports made offline go out when the network is back.
        val callback = object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) {
                outbox.flush()
                main.post { autoplay?.online() }
            }
        }
        app.getSystemService(ConnectivityManager::class.java)?.registerDefaultNetworkCallback(callback)
        network = callback
        created
    }

    /** Main thread only. */
    fun carAutoplay(context: Context): CarAutoplay = autoplay ?: run {
        val app = context.applicationContext
        val created = createCarAutoplay(app, controller(app))
        carReceiver = CarEnvironment.watch(app, created::connectionChanged)
        autoplay = created
        created
    }

    private fun createCarAutoplay(app: Context, controller: PlayerController): CarAutoplay {
        val prefs = Prefs(app)
        val api = api(app)
        lateinit var autoplay: CarAutoplay
        val car = object : CarAutoplay.Car {
            override fun connection() = carConnection(app)
            override fun otherAudio() = Fjolka.otherAudio(app)
            override fun enabled() = prefs.carAutoplay
            override fun setUp() = prefs.origin != null && prefs.userId != 0L
            override fun autoAttached() = Fjolka.autoAttached()
        }
        val player = object : CarAutoplay.Playback {
            override val wanted get() = controller.player.playWhenReady && controller.current != null
            override val hasQueue get() = controller.entries.isNotEmpty()
            override fun resume() = controller.play(byListener = false)
            override fun startFresh(allowed: () -> Boolean) {
                val tree = BrowseTree(app, api) { prefs.range }
                io.execute {
                    var code = "nothing to play"
                    val mix = try {
                        tree.discoveryMix()
                    } catch (e: ApiException) {
                        code = if (e.status == 401) "unauthorized" else "offline"
                        null
                    } catch (_: IOException) {
                        code = "offline"
                        null
                    }
                    main.post {
                        when {
                            mix == null -> autoplay.failed(code)
                            !allowed() -> Unit
                            else -> {
                                // Someone else may have filled the queue meanwhile.
                                if (controller.entries.isEmpty()) controller.startQueue(mix.tracks, mix.index, mix.source)
                                controller.play(byListener = false)
                            }
                        }
                    }
                }
            }
        }
        autoplay = CarAutoplay(
            { clock() }, { delay, action -> main.postDelayed({ action() }, delay) }, car, player,
        ) { Log.i(CarAutoplay.TAG, it) }
        controller.onUserPause = autoplay::pausedByListener
        controller.onUserPlay = autoplay::playedByListener
        controller.onInterrupted = autoplay::interrupted
        controller.onHalted = autoplay::failed
        return autoplay
    }

    /** Main thread only. */
    fun updater(context: Context): AppUpdater = updater ?: run {
        val app = context.applicationContext
        val controller = controller(app)
        val worker = Executors.newSingleThreadExecutor()
        val post: (() -> Unit) -> Unit = { action -> main.post { action() } }
        val created = AppUpdater(
            Prefs(app), api(app), UpdateStore(File(app.cacheDir, "update")), SystemPhone(app, worker, post),
            AppUpdater.Config(updates, BuildConfig.VERSION_CODE.toLong(), BuildConfig.VERSION_NAME, System::currentTimeMillis),
            worker, post, { UpdateJob.soon(app) },
        ) { Log.i(AppUpdater.TAG, it) }
        updater = created
        controller.onQuiet = { if (created.waiting()) UpdateJob.soon(app) }
        if (updates) UpdateJob.daily(app)
        created
    }

    /** For tests: forget everything, as a new process would. */
    fun reset(context: Context) {
        network?.let { context.getSystemService(ConnectivityManager::class.java)?.unregisterNetworkCallback(it) }
        network = null
        updater = null
        updates = !BuildConfig.DEBUG
        carReceiver?.let(context.applicationContext::unregisterReceiver)
        carReceiver = null
        autoplay = null
        main.removeCallbacksAndMessages(null)
        carConnection = CarEnvironment::connection
        otherAudio = CarEnvironment::otherAudio
        autoAttached = { false }
        controller?.player?.release()
        controller = null
        http = null
        playerFactory = PlayerFactory::create
        clock = SystemClock::elapsedRealtime
    }
}
