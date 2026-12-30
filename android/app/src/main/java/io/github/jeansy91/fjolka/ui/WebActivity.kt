package io.github.jeansy91.fjolka.ui

import android.annotation.SuppressLint
import android.app.SearchManager
import android.content.ActivityNotFoundException
import android.content.ComponentName
import android.content.Intent
import android.content.res.Configuration
import android.graphics.Color
import android.net.Uri
import android.net.http.SslError
import android.os.Build
import android.os.Bundle
import android.os.SystemClock
import android.provider.Settings
import android.provider.MediaStore
import android.view.View
import android.view.ViewGroup
import android.webkit.CookieManager
import android.webkit.RenderProcessGoneDetail
import android.webkit.SslErrorHandler
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.core.content.ContextCompat
import androidx.core.net.toUri
import androidx.core.view.ViewCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.lifecycle.Lifecycle
import androidx.media3.common.MediaItem
import androidx.media3.session.MediaController
import androidx.media3.session.SessionToken
import com.google.common.util.concurrent.ListenableFuture
import io.github.jeansy91.fjolka.BuildConfig
import io.github.jeansy91.fjolka.Fjolka
import io.github.jeansy91.fjolka.R
import io.github.jeansy91.fjolka.bridge.PageMessage
import io.github.jeansy91.fjolka.bridge.WebBridge
import io.github.jeansy91.fjolka.cast.CastSearch
import io.github.jeansy91.fjolka.covers.PageImages
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.net.ServerAddress
import io.github.jeansy91.fjolka.offline.OfflineWeb
import io.github.jeansy91.fjolka.offline.Reach
import io.github.jeansy91.fjolka.output.AudioOutputs
import io.github.jeansy91.fjolka.output.OutputPicker
import io.github.jeansy91.fjolka.service.PlaybackService
import io.github.jeansy91.fjolka.update.AppUpdater
import java.io.ByteArrayInputStream

/** The web app of the server in a WebView, with the native player behind it. */
class WebActivity : ComponentActivity() {
    private lateinit var prefs: Prefs
    private lateinit var root: FrameLayout
    private var web: WebView? = null
    private var errorView: View? = null
    private var bridge: WebBridge? = null
    private lateinit var castSearch: CastSearch
    private lateinit var audioOutputs: AudioOutputs
    private var browser: ListenableFuture<MediaController>? = null
    private var origin = ""
    private var failed = false
    private lateinit var offlineWeb: OfflineWeb
    private lateinit var images: PageImages
    private lateinit var reach: Reach
    /** The page on screen came from the phone's copy, not from the server. */
    @Volatile
    private var fromShell = false
    /** An activity the app started may be on top of this one. */
    private var covered = false
    /** A page has loaded in this WebView. */
    private var shown = false
    private val reachChanged: (Boolean) -> Unit = ::onReach
    private var files: ValueCallback<Array<android.net.Uri>>? = null

    private val chooser = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        files?.onReceiveValue(WebChromeClient.FileChooserParams.parseResult(result.resultCode, result.data))
        files = null
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        prefs = Prefs(this)
        val server = prefs.origin
        if (server == null) {
            startActivity(Intent(this, SetupActivity::class.java))
            finish()
            return
        }
        origin = server
        WebView.setWebContentsDebuggingEnabled(BuildConfig.DEBUG)

        root = FrameLayout(this)
        setContentView(root)
        // The page doesn't know the system bars: keep it clear of them and the keyboard.
        ViewCompat.setOnApplyWindowInsetsListener(root) { view, insets ->
            val bars = insets.getInsets(
                WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout() or WindowInsetsCompat.Type.ime(),
            )
            view.setPadding(bars.left, bars.top, bars.right, bars.bottom)
            WindowInsetsCompat.CONSUMED
        }
        applyTheme()

        Fjolka.controller(this)
        castSearch = CastSearch(this) { bridge?.send(it) }
        audioOutputs = AudioOutputs(this) { bridge?.send(it) }
        reach = Fjolka.reach(this)
        offlineWeb = Fjolka.offlineWeb(this)
        images = Fjolka.pageImages(this)
        reach.listen(reachChanged)
        Fjolka.updater(this).onChanged = ::sendApp
        // Binding the service lets Media3 bring it to the foreground once something plays.
        browser = MediaController.Builder(this, SessionToken(this, ComponentName(this, PlaybackService::class.java))).buildAsync()
        startPage()

        if (savedInstanceState == null) playSpoken(intent)

        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                val view = web
                if (errorView == null && view != null && view.canGoBack()) view.goBack() else moveTaskToBack(true)
            }
        })
    }

    // A WebView with its bridge, showing the server's web app.
    private fun startPage() {
        val bridge = WebBridge(origin, Fjolka.controller(this), ::applyTheme, ::onApp).also { this.bridge = it }
        shown = false
        web = createWebView().also {
            // Below the error view, if that is up.
            root.addView(it, 0, ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
            bridge.attach(it)
            it.loadUrl("$origin/")
        }
        // Loaded normally; the check runs beside it.
        reach.check()
    }

    private fun onReach(offline: Boolean) {
        val view = web ?: return
        if (offline) {
            // The server's page isn't there yet or failed: now there is another way to show it.
            if ((!shown || failed) && offlineWeb.ready()) view.loadUrl(view.url ?: "$origin/")
        } else if (fromShell || failed) {
            // Playing is native and goes on.
            view.reload()
        }
    }

    // The page itself didn't come: from the phone if that can be, else the error.
    private fun unreachable(view: WebView) {
        failed = true
        // Already from the phone, or nothing there to show: nothing left to try.
        if (fromShell || !offlineWeb.ready()) return showError()
        // A change of the state loads again, see onReach.
        if (reach.offline) view.post { view.reload() } else reach.lost()
    }

    // The page's messages about the app itself.
    private fun onApp(message: PageMessage) {
        val updater = Fjolka.updater(this)
        when (message) {
            is PageMessage.Update -> when (message.action) {
                PageMessage.Update.Action.ALLOW -> allowInstalling()
                PageMessage.Update.Action.CHECK -> updater.check(AppUpdater.Why.ASKED)
                PageMessage.Update.Action.INSTALL -> updater.install(::allowInstalling)
            }
            // Not while the app is off the screen: onStop wouldn't end it.
            PageMessage.CastSearch ->
                if (lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) castSearch.start() else castSearch.decline()
            // Off the screen there is nothing to put a dialog over.
            PageMessage.OutputPicker ->
                if (lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) OutputPicker.show(this)
            else -> {
                sendApp()
                audioOutputs.report()
                // Someone is signed in now, which asking the server needs.
                updater.check(AppUpdater.Why.OPENED)
            }
        }
    }

    private fun sendApp() {
        bridge?.send(Fjolka.updater(this).message().toString())
    }

    // Coming back starts the activity again, which tells the page.
    private fun allowInstalling() {
        try {
            startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, "package:$packageName".toUri()))
        } catch (_: ActivityNotFoundException) {
            // No such setting on this device.
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        playSpoken(intent)
    }

    // The assistant's "play X": the session does what it does for the car.
    private fun playSpoken(intent: Intent) {
        if (intent.action != MediaStore.INTENT_ACTION_MEDIA_PLAY_FROM_SEARCH) return
        val query = intent.getStringExtra(SearchManager.QUERY).orEmpty()
        val pending = browser ?: return
        pending.addListener({
            val controller = try {
                pending.get()
            } catch (_: Exception) {
                return@addListener
            }
            val request = MediaItem.RequestMetadata.Builder().setSearchQuery(query).build()
            controller.setMediaItem(MediaItem.Builder().setRequestMetadata(request).build())
            controller.prepare()
            controller.play()
        }, ContextCompat.getMainExecutor(this))
    }

    @SuppressLint("SetJavaScriptEnabled") // the web app of the own server needs it
    private fun createWebView() = WebView(this).apply {
        setBackgroundColor(Color.TRANSPARENT)
        settings.javaScriptEnabled = true
        settings.domStorageEnabled = true
        settings.mediaPlaybackRequiresUserGesture = false
        settings.allowFileAccess = false
        settings.allowContentAccess = false
        settings.userAgentString = "${settings.userAgentString} ${userAgentSuffix(Build.MODEL)}"
        webViewClient = client
        webChromeClient = object : WebChromeClient() {
            override fun onShowFileChooser(
                view: WebView,
                callback: ValueCallback<Array<android.net.Uri>>,
                params: FileChooserParams,
            ): Boolean {
                files?.onReceiveValue(null)
                files = callback
                return try {
                    chooser.launch(params.createIntent())
                    true
                } catch (_: ActivityNotFoundException) {
                    files = null
                    false
                }
            }
        }
    }

    private val client = object : WebViewClient() {
        override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
            val url = request.url
            if (!request.isForMainFrame || ServerAddress.sameOrigin(url.toString(), origin)) return false
            // Everything else belongs in the browser; other schemes are dropped.
            if (url.scheme in listOf("http", "https", "mailto")) {
                try {
                    startActivity(Intent(Intent.ACTION_VIEW, url.toString().toUri()).addCategory(Intent.CATEGORY_BROWSABLE))
                } catch (_: ActivityNotFoundException) {
                    // No browser: stay where we are.
                }
            }
            return true
        }

        // A background thread. Online only images come from the app, see PageImages.
        override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse? {
            val answer = offlineWeb.intercept(request.method, request.url.toString())
            if (request.isForMainFrame && ServerAddress.sameOrigin(request.url.toString(), origin)) {
                fromShell = answer != null
            }
            if (answer == null) {
                if (request.isForMainFrame) return null
                return images.intercept(request.method, request.url.toString(), request.requestHeaders)
            }
            val type = answer.type.substringBefore(';')
            val charset = if (answer.type.contains("charset=")) answer.type.substringAfter("charset=") else null
            return WebResourceResponse(
                type, charset, answer.status, if (answer.status == 200) "OK" else "Service Unavailable",
                answer.headers, ByteArrayInputStream(answer.body),
            )
        }

        override fun onPageStarted(view: WebView, url: String?, favicon: android.graphics.Bitmap?) {
            failed = false
        }

        override fun onPageFinished(view: WebView, url: String?) {
            if (!failed) {
                shown = true
                hideError()
            }
        }

        override fun onReceivedError(view: WebView, request: WebResourceRequest, error: WebResourceError) {
            if (request.isForMainFrame) unreachable(view)
        }

        override fun onReceivedHttpError(view: WebView, request: WebResourceRequest, response: WebResourceResponse) {
            if (request.isForMainFrame && response.statusCode >= 500) unreachable(view)
        }

        override fun onReceivedSslError(view: WebView, handler: SslErrorHandler, error: SslError) {
            handler.cancel()
            if (ServerAddress.sameOrigin(error.url, origin)) showError()
        }

        // The page is thrown away, the player isn't: start the page again, unless it keeps crashing.
        override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
            destroyWebView()
            if (crashes.mayRestart(SystemClock.elapsedRealtime())) recreate() else showError()
            return true
        }
    }

    private fun showError() {
        failed = true
        if (errorView != null) return
        val view = layoutInflater.inflate(R.layout.view_error, root, false)
        view.findViewById<android.widget.TextView>(R.id.error_server).text = origin
        view.findViewById<View>(R.id.retry).setOnClickListener {
            hideError()
            if (web == null) startPage() else web?.loadUrl("$origin/")
        }
        view.findViewById<View>(R.id.change_server).setOnClickListener {
            startActivity(Intent(this, SetupActivity::class.java))
        }
        web?.visibility = View.INVISIBLE
        root.addView(view)
        errorView = view
    }

    private fun hideError() {
        errorView?.let(root::removeView)
        errorView = null
        web?.visibility = View.VISIBLE
    }

    // The page says which colour it has, so the bars around it match.
    private fun applyTheme() {
        val night = resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK == Configuration.UI_MODE_NIGHT_YES
        val stored = prefs.themeBackground
        val color = stored?.let(Color::parseColor) ?: getColor(R.color.background)
        val dark = if (stored != null) prefs.themeDark else night
        root.setBackgroundColor(color)
        WindowCompat.getInsetsController(window, root).apply {
            isAppearanceLightStatusBars = !dark
            isAppearanceLightNavigationBars = !dark
        }
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        if (origin.isEmpty()) return
        applyTheme()
        if (errorView != null) {
            hideError()
            showError()
        }
    }

    // Every start ends here, startActivity and the ActivityResult launcher too.
    @Suppress("OVERRIDE_DEPRECATION", "DEPRECATION")
    override fun startActivityForResult(intent: Intent, requestCode: Int, options: Bundle?) {
        super.startActivityForResult(intent, requestCode, options)
        covered = true
    }

    override fun onStart() {
        super.onStart()
        covered = false
        if (origin.isEmpty()) return
        Fjolka.controller(this).setVisible(true)
        Fjolka.downloads(this).shown()
        Fjolka.updater(this).shown()
        audioOutputs.start()
    }

    // The output switcher is a system dialog above us, and choosing the phone's own
    // speaker there need not change which devices are connected.
    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus && origin.isNotEmpty()) audioOutputs.refresh()
    }

    // The WebView is not paused: the page keeps mirroring the player.
    override fun onStop() {
        if (origin.isNotEmpty()) {
            castSearch.stop()
            audioOutputs.stop()
            Fjolka.controller(this).setVisible(false)
            CookieManager.getInstance().flush()
            // Only when the app is really left: changing the launcher component removes the
            // task, and with it the page under the file chooser, the browser or a setting.
            if (!isChangingConfigurations && !covered) AppIcon.apply(this, prefs.themeName)
        }
        super.onStop()
    }

    private fun destroyWebView() {
        bridge?.detach()
        // After the bridge: the page it searched for is gone.
        castSearch.stop()
        web?.let {
            root.removeView(it)
            it.destroy()
        }
        web = null
    }

    override fun onDestroy() {
        if (web != null) destroyWebView()
        if (origin.isNotEmpty()) {
            reach.unlisten(reachChanged)
            audioOutputs.stop()
            Fjolka.updater(this).onChanged = null
        }
        browser?.let(MediaController::releaseFuture)
        browser = null
        super.onDestroy()
    }

    private companion object {
        // Outlives the activity, which each restart replaces.
        val crashes = CrashLimit()
    }
}

// What the app adds to the WebView's user agent. The page names the device after
// the model, which newer WebViews leave out (web/src/lib/deviceName.ts).
internal fun userAgentSuffix(model: String): String =
    if (model.isBlank()) "FjolkaApp/0.1" else "FjolkaApp/0.1 Model/${Uri.encode(model)}"
