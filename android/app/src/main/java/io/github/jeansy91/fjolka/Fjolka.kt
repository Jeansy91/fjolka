package io.github.jeansy91.fjolka

import android.annotation.SuppressLint
import android.content.BroadcastReceiver
import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.util.Log
import androidx.media3.exoplayer.ExoPlayer
import io.github.jeansy91.fjolka.bridge.PageMessage
import io.github.jeansy91.fjolka.cache.Caching
import io.github.jeansy91.fjolka.cache.Prefetcher
import io.github.jeansy91.fjolka.cache.SongCache
import io.github.jeansy91.fjolka.covers.CoverCache
import io.github.jeansy91.fjolka.covers.PageImages
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.downloads.AudioCheck
import io.github.jeansy91.fjolka.downloads.Collections
import io.github.jeansy91.fjolka.downloads.DownloadJob
import io.github.jeansy91.fjolka.downloads.DownloadStore
import io.github.jeansy91.fjolka.downloads.Downloader
import io.github.jeansy91.fjolka.downloads.Downloads
import io.github.jeansy91.fjolka.downloads.FileFetch
import io.github.jeansy91.fjolka.downloads.Jobs
import io.github.jeansy91.fjolka.downloads.Sync
import io.github.jeansy91.fjolka.net.Api
import io.github.jeansy91.fjolka.net.ApiException
import io.github.jeansy91.fjolka.net.HealthCheck
import io.github.jeansy91.fjolka.offline.CarFallback
import io.github.jeansy91.fjolka.offline.OfflineServer
import io.github.jeansy91.fjolka.offline.OfflineWeb
import io.github.jeansy91.fjolka.offline.Reach
import io.github.jeansy91.fjolka.offline.StatusStore
import io.github.jeansy91.fjolka.offline.WebShell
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
    private const val HEALTH_MS = 4000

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

    /** Replaced by tests. */
    var jobs: (Context) -> Jobs = DownloadJob::Scheduler
    var audioCheck: AudioCheck = AudioCheck.EXTRACTOR
    var freeSpace: (File) -> Long = ::usableSpace
    var retryPause: (Long) -> Unit = Thread::sleep
    var metered: (Context) -> Boolean = ::onMetered

    // What clearing other apps' caches would free isn't counted on: there is a reserve.
    @SuppressLint("UsableSpace")
    private fun usableSpace(dir: File): Long = dir.apply { mkdirs() }.usableSpace

    private fun onMetered(context: Context): Boolean =
        context.getSystemService(ConnectivityManager::class.java)?.isActiveNetworkMetered != false

    private var songCache: SongCache? = null
    private var prefetcher: Prefetcher? = null
    private var caching: Caching? = null
    private var store: DownloadStore? = null
    private var reach: Reach? = null
    private var reachWorker: ExecutorService? = null
    private var status: StatusStore? = null
    private var shell: WebShell? = null
    private var offlineServer: OfflineServer? = null
    private var pageImages: PageImages? = null
    private var imageWorker: ExecutorService? = null
    private var downloads: Downloads? = null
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

    @Synchronized
    fun store(context: Context): DownloadStore = store ?: run {
        val app = context.applicationContext
        val prefs = Prefs(app)
        DownloadStore(app, File(app.filesDir, "downloads")).also {
            it.select(prefs.serverKey, prefs.userId)
            store = it
        }
    }

    @Synchronized
    fun songCache(context: Context): SongCache = songCache ?: run {
        val app = context.applicationContext
        val dir = File(app.filesDir, "songcache")
        SongCache(dir, Prefs(app), { freeSpace(dir) }, { audioCheck.durationMs(it) }).also { songCache = it }
    }

    @Synchronized
    fun reach(context: Context): Reach = reach ?: run {
        val app = context.applicationContext
        val prefs = Prefs(app)
        val connectivity = app.getSystemService(ConnectivityManager::class.java)
        val worker = Executors.newSingleThreadExecutor().also { reachWorker = it }
        Reach(
            network = { connectivity?.activeNetwork != null },
            probe = { prefs.origin?.let { HealthCheck.answers(it, HEALTH_MS) } ?: true },
            forced = { prefs.offlineMode },
            worker, main,
        ).also { reach = it }
    }

    @Synchronized
    private fun status(context: Context): StatusStore = status ?: run {
        val app = context.applicationContext
        StatusStore(File(app.filesDir, "offline/status.json"), Prefs(app)).also { status = it }
    }

    @Synchronized
    private fun shell(context: Context): WebShell = shell ?: run {
        val app = context.applicationContext
        WebShell(File(app.filesDir, "offline/web"), api(app), http(app), Prefs(app)).also { shell = it }
    }

    @Synchronized
    fun pageImages(context: Context): PageImages = pageImages ?: run {
        val app = context.applicationContext
        val prefs = Prefs(app)
        val reach = reach(app)
        val worker = Executors.newSingleThreadExecutor().also { imageWorker = it }
        PageImages(File(app.cacheDir, "pageimages"), http(app), { prefs.origin }, { reach.offline }, worker)
            .also { pageImages = it }
    }

    @Synchronized
    fun offlineServer(context: Context): OfflineServer = offlineServer ?: run {
        val app = context.applicationContext
        val prefs = Prefs(app)
        val downloads = store(app)
        val covers = CoverCache(File(app.cacheDir, "covers"), http(app), permanent = downloads::cover) { prefs.origin }
        val outbox = ReportOutbox(File(app.filesDir, "reports.json"), prefs, api(app))
        val images = pageImages(app)
        val cover = { album: Long, rev: Long -> covers.cached(album, rev) ?: images.stored(album, rev) }
        OfflineServer(downloads, status(app), outbox::pending, cover, shell(app)::csp)
            .also { offlineServer = it }
    }

    fun offlineWeb(context: Context): OfflineWeb {
        val app = context.applicationContext
        return OfflineWeb(reach(app), shell(app), offlineServer(app), status(app), Prefs(app))
    }

    /** For what the car shows and plays: from the downloads when the server is away. */
    fun carApi(context: Context): Api {
        val prefs = Prefs(context.applicationContext)
        return Api({ prefs.origin }, http(context), CarFallback(reach(context), offlineServer(context)))
    }

    /** Main thread only. */
    fun downloads(context: Context): Downloads = downloads ?: run {
        val app = context.applicationContext
        val controller = controller(app)
        downloads ?: createDownloads(app, controller)
    }

    /** Main thread only. */
    fun prefetcher(context: Context): Prefetcher {
        controller(context)
        return prefetcher!!
    }

    private fun createDownloads(app: Context, controller: PlayerController): Downloads {
        val prefs = Prefs(app)
        val api = api(app)
        val library = store(app)
        val reach = reach(app)
        val connectivity = app.getSystemService(ConnectivityManager::class.java)
        val dir = File(app.filesDir, "downloads")
        val free = { freeSpace(dir) }
        val cache = songCache(app)
        val downloader = Downloader(
            library, http(app), prefs, audioCheck, free,
            reachable = { prefs.origin?.let { HealthCheck.answers(it, HEALTH_MS) } == true },
            pause = retryPause, makeRoom = cache::makeRoom,
        )
        val created = Downloads(
            library, Sync(app, api, library, prefs), downloader, reach, prefs, status(app), shell(app), api,
            jobs(app), main, free, reclaimable = { cache.bytes },
            metered = { connectivity?.isActiveNetworkMetered != false },
            visible = { controller.visible },
            playing = { controller.playingFile },
            onSongs = controller::localChanged,
            onBack = { controller.outbox.flush() },
        )
        downloads = created
        val prefetch = Prefetcher(
            controller, cache, prefs, FileFetch(
                http(app), audioCheck, { freeSpace(File(app.filesDir, "songcache")) }, reserve = SongCache.RESERVE,
            ),
            api, Collections(app, api), library::tracksOnPhone,
            offline = { reach.offline }, metered = { metered(app) }, busy = { created.busy }, main,
        )
        val page = Caching(cache, prefetch, prefs, jobs(app), main)
        prefetcher = prefetch
        caching = page
        reach.listen { prefetch.retry() }
        controller.onPage = { message, sink ->
            created.onPage(message, sink)
            page.onPage(message, sink)
            // Signed out.
            if (message is PageMessage.Stop && message.forget) pageImages(app).clear()
        }
        controller.onDetached = { sink ->
            created.detach(sink)
            page.detach(sink)
        }
        controller.onReset = {
            status(app).delete()
            pageImages(app).clear()
            prefs.offlineMode = false
            page.forget()
            created.signedOut()
        }
        return created
    }

    /** Main thread only. */
    fun controller(context: Context): PlayerController = controller ?: run {
        val app = context.applicationContext
        val prefs = Prefs(app)
        val api = api(app)
        val outbox = ReportOutbox(File(app.filesDir, "reports.json"), prefs, api)
        val created = PlayerController(
            playerFactory(app, http(app)), prefs, api, io,
            PlaybackStore(File(app.filesDir, "playback.json")), outbox, clock, store(app), songCache(app),
        )
        controller = created
        val reach = reach(app)
        created.offline = { reach.offline }
        created.onStreamFailed = reach::failed
        created.onActivity = {
            reach.watch { created.visible || created.current != null && created.player.playWhenReady }
        }
        createDownloads(app, created)
        // Reports made offline go out when the network is back.
        val callback = object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) {
                prefetcher?.retry()
                outbox.flush()
                reach.check()
                main.post { autoplay?.online() }
            }

            override fun onLost(network: Network) = reach.check()

            // Whether there is a data limit.
            override fun onCapabilitiesChanged(network: Network, capabilities: NetworkCapabilities) {
                prefetcher?.changed()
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
        val api = carApi(app)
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
        caching?.close()
        caching = null
        prefetcher?.close()
        prefetcher = null
        controller?.player?.release()
        controller = null
        songCache?.close()
        songCache = null
        metered = ::onMetered
        downloads?.close()
        downloads = null
        reachWorker?.shutdownNow()
        reachWorker = null
        reach = null
        offlineServer = null
        imageWorker?.shutdownNow()
        imageWorker = null
        pageImages = null
        shell = null
        status = null
        store?.close()
        store = null
        jobs = DownloadJob::Scheduler
        audioCheck = AudioCheck.EXTRACTOR
        freeSpace = ::usableSpace
        retryPause = Thread::sleep
        http = null
        playerFactory = PlayerFactory::create
        clock = SystemClock::elapsedRealtime
    }
}
