package io.github.jeansy91.fjolka.cast

import android.content.Context
import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.net.wifi.WifiManager
import android.os.Build
import android.os.Handler
import android.os.Looper

/**
 * Looks for Chromecasts on the phone's Wi-Fi for a few seconds, for a server
 * that can't (docs/android.md). The page hears of each device as it appears and
 * once more, with `done`, when the search is over. Call on the main thread;
 * whatever fails just means fewer devices.
 */
class CastSearch(context: Context, private val send: (String) -> Unit) {
    private val app = context.applicationContext
    private val main = Handler(Looper.getMainLooper())
    private var running: Run? = null

    /** A running search goes on; the page is told what it has so far. */
    fun start() {
        running?.let { return it.report(false) }
        val run = Run()
        running = run
        run.begin()
    }

    /** Says that there is nothing to wait for. */
    fun decline() = send(CastFinds().message(true).toString())

    fun stop() {
        running?.end()
    }

    private inner class Run : NsdManager.DiscoveryListener {
        private val finds = CastFinds()
        private var nsd: NsdManager? = null
        private var lock: WifiManager.MulticastLock? = null
        // Android before 14 refuses to resolve two at once, so one after the other.
        private val waiting = ArrayDeque<NsdServiceInfo>()
        private val seen = HashSet<String>()
        private var resolving = false
        private var retries = 0
        private val timeout = Runnable { end() }
        private val next = Runnable { resolveNext() }

        private val over get() = running !== this

        fun begin() {
            try {
                lock = app.getSystemService(WifiManager::class.java)?.createMulticastLock("fjolka:cast")?.apply {
                    setReferenceCounted(false)
                    acquire()
                }
            } catch (_: RuntimeException) {
                // Some phones answer without the lock.
            }
            try {
                val manager = app.getSystemService(NsdManager::class.java) ?: return end()
                manager.discoverServices(SERVICE, NsdManager.PROTOCOL_DNS_SD, this)
                nsd = manager
            } catch (_: RuntimeException) {
                return end()
            }
            main.postDelayed(timeout, SEARCH_MS)
        }

        fun end() {
            if (over) return
            running = null
            main.removeCallbacks(timeout)
            main.removeCallbacks(next)
            try {
                nsd?.stopServiceDiscovery(this)
            } catch (_: RuntimeException) {
                // It never started.
            }
            try {
                lock?.takeIf { it.isHeld }?.release()
            } catch (_: RuntimeException) {
                // Already gone.
            }
            report(true)
        }

        fun report(done: Boolean) = send(finds.message(done).toString())

        // The callbacks come on other threads.

        override fun onServiceFound(service: NsdServiceInfo) {
            main.post {
                if (over || seen.size >= MAX_SERVICES || !seen.add(service.serviceName.orEmpty())) return@post
                waiting.addLast(service)
                resolveNext()
            }
        }

        override fun onStartDiscoveryFailed(serviceType: String, errorCode: Int) {
            main.post { end() }
        }

        override fun onDiscoveryStarted(serviceType: String) = Unit
        override fun onDiscoveryStopped(serviceType: String) = Unit
        override fun onServiceLost(service: NsdServiceInfo) = Unit
        override fun onStopDiscoveryFailed(serviceType: String, errorCode: Int) = Unit

        @Suppress("DEPRECATION") // The newer way needs Android 14; this one works everywhere.
        private fun resolveNext() {
            if (over || resolving) return
            val service = waiting.removeFirstOrNull() ?: return
            resolving = true
            val listener = object : NsdManager.ResolveListener {
                override fun onServiceResolved(info: NsdServiceInfo) {
                    main.post { resolved(info) }
                }

                override fun onResolveFailed(info: NsdServiceInfo, errorCode: Int) {
                    main.post { failed(service, errorCode) }
                }
            }
            try {
                nsd?.resolveService(service, listener)
            } catch (_: RuntimeException) {
                resolving = false
                main.post(next)
            }
        }

        private fun resolved(info: NsdServiceInfo) {
            if (over) return
            resolving = false
            val device = try {
                castDevice(info.serviceName.orEmpty(), info.attributes, addresses(info), info.port)
            } catch (_: RuntimeException) {
                null
            }
            if (device != null && finds.add(device)) report(false)
            resolveNext()
        }

        private fun failed(service: NsdServiceInfo, errorCode: Int) {
            if (over) return
            resolving = false
            // The resolve of an earlier search may still be going on.
            if (errorCode == NsdManager.FAILURE_ALREADY_ACTIVE && retries++ < MAX_RETRIES) {
                waiting.addFirst(service)
                main.postDelayed(next, RETRY_MS)
            } else {
                resolveNext()
            }
        }

        @Suppress("DEPRECATION")
        private fun addresses(info: NsdServiceInfo) =
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) info.hostAddresses else listOfNotNull(info.host)
    }

    private companion object {
        const val SERVICE = "_googlecast._tcp"
        const val SEARCH_MS = 4_000L
        const val RETRY_MS = 200L
        const val MAX_RETRIES = 10
        const val MAX_SERVICES = 64
    }
}
