package io.github.jeansy91.fjolka.bridge

import android.annotation.SuppressLint
import android.net.Uri
import android.webkit.WebView
import androidx.webkit.JavaScriptReplyProxy
import androidx.webkit.WebMessageCompat
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import io.github.jeansy91.fjolka.net.ServerAddress
import io.github.jeansy91.fjolka.player.PageSink
import io.github.jeansy91.fjolka.player.PlayerController

/**
 * Gives pages of the server's origin, and only those, `window.fjolkaNative`
 * (docs/android.md). Without WebView support for it the page plays by itself.
 */
class WebBridge(
    private val origin: String,
    private val controller: PlayerController,
    private val onTheme: () -> Unit,
    /** `hello` and the messages the activity handles. */
    private val onApp: (PageMessage) -> Unit,
) {
    private var proxy: JavaScriptReplyProxy? = null
    private var sink: PageSink? = null

    @SuppressLint("RequiresFeature") // checked right here
    fun attach(view: WebView) {
        if (!WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)) return
        WebViewCompat.addWebMessageListener(view, NAME, setOf(origin), ::receive)
    }

    @SuppressLint("RequiresFeature") // only called by the listener, which needs it
    private fun receive(
        view: WebView,
        message: WebMessageCompat,
        sourceOrigin: Uri,
        isMainFrame: Boolean,
        replyProxy: JavaScriptReplyProxy,
    ) {
        if (!isMainFrame || !ServerAddress.sameOrigin(sourceOrigin.toString(), origin)) return
        if (message.type != WebMessageCompat.TYPE_STRING) return
        val parsed = PageMessage.parse(message.data) ?: return
        // A new page load comes with a new proxy.
        if (proxy !== replyProxy) {
            proxy = replyProxy
            sink = PageSink { replyProxy.postMessage(it) }
        }
        controller.onPageMessage(parsed, sink!!)
        when (parsed) {
            is PageMessage.Theme -> onTheme()
            // After the controller's answer: the page waits for that one.
            is PageMessage.Hello, is PageMessage.Update, PageMessage.CastSearch, PageMessage.OutputPicker ->
                onApp(parsed)
            else -> Unit
        }
    }

    /** A message that isn't the player's; nothing without a page. */
    fun send(text: String) {
        sink?.send(text)
    }

    fun detach() {
        sink?.let(controller::detach)
        sink = null
        proxy = null
    }

    private companion object {
        const val NAME = "fjolkaNative"
    }
}
