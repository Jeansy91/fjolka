package io.github.jeansy91.fjolka

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.os.SystemClock
import androidx.media3.exoplayer.ExoPlayer
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.net.Api
import io.github.jeansy91.fjolka.net.ServerHttp
import io.github.jeansy91.fjolka.player.PlaybackStore
import io.github.jeansy91.fjolka.player.PlayerController
import io.github.jeansy91.fjolka.player.PlayerFactory
import io.github.jeansy91.fjolka.player.ReportOutbox
import java.io.File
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

    private var http: ServerHttp? = null
    private var controller: PlayerController? = null
    private var network: ConnectivityManager.NetworkCallback? = null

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
            override fun onAvailable(network: Network) = outbox.flush()
        }
        app.getSystemService(ConnectivityManager::class.java)?.registerDefaultNetworkCallback(callback)
        network = callback
        created
    }

    /** For tests: forget everything, as a new process would. */
    fun reset(context: Context) {
        network?.let { context.getSystemService(ConnectivityManager::class.java)?.unregisterNetworkCallback(it) }
        network = null
        controller?.player?.release()
        controller = null
        http = null
        playerFactory = PlayerFactory::create
        clock = SystemClock::elapsedRealtime
    }
}
