package io.github.jeansy91.fjolka

import android.util.Log
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import io.github.jeansy91.fjolka.covers.PageImages
import io.github.jeansy91.fjolka.net.ServerHttp
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicReference
import kotlin.concurrent.thread

/** What only a real WebView shows: how it reads the images the app answers with. */
@RunWith(AndroidJUnit4::class)
class PageImagesWebViewTest {
    private val instrumentation = InstrumentationRegistry.getInstrumentation()
    private val app = instrumentation.targetContext
    private val dir = File(app.cacheDir, "pageimages-test")
    private val worker = Executors.newSingleThreadExecutor()
    private val requests = CopyOnWriteArrayList<String>()
    private val socket = ServerSocket(0, 100, InetAddress.getByName("127.0.0.1"))
    private val origin = "http://127.0.0.1:${socket.localPort}"

    @After
    fun tearDown() {
        socket.close()
        worker.shutdownNow()
        dir.deleteRecursively()
    }

    @Test
    fun aSecondVisitNeedsNoRequests() {
        dir.deleteRecursively()
        thread(isDaemon = true) {
            while (!socket.isClosed) {
                val client = runCatching { socket.accept() }.getOrNull() ?: break
                thread(isDaemon = true) { runCatching { client.use(::answer) } }
            }
        }
        assertEquals("loaded ${COUNT - 1}, failed 1", visit())
        assertEquals(COUNT, requests.size)

        requests.clear()
        assertEquals("loaded ${COUNT - 1}, failed 1", visit())
        // Only the one the server doesn't have.
        assertEquals(1, requests.size)
        assertTrue(requests.single().contains("/albums/$MISSING/"))
    }

    /** Opens the page in a new WebView without a cache of its own. */
    private fun visit(): String {
        val images = PageImages(dir, ServerHttp({ origin }, { null }), { origin }, { false }, worker)
        val title = AtomicReference("")
        val done = CountDownLatch(1)
        val view = AtomicReference<WebView>()
        val started = System.nanoTime()
        instrumentation.runOnMainSync {
            view.set(
                WebView(app).apply {
                    settings.javaScriptEnabled = true
                    clearCache(true)
                    webViewClient = object : WebViewClient() {
                        override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest) =
                            images.intercept(request.method, request.url.toString(), request.requestHeaders)

                        // Fires once all images have loaded or failed.
                        override fun onPageFinished(view: WebView, url: String?) {
                            view.evaluateJavascript("`loaded \${loaded}, failed \${failed}`") {
                                title.set(it.trim('"'))
                                done.countDown()
                            }
                        }
                    }
                    loadUrl("$origin/")
                },
            )
        }
        assertTrue("the page didn't finish", done.await(60, TimeUnit.SECONDS))
        Log.i("PageImages", "${title.get()}: ${(System.nanoTime() - started) / 1_000_000} ms, ${requests.size} requests")
        instrumentation.runOnMainSync { view.get().destroy() }
        return title.get()
    }

    private fun answer(client: Socket) {
        val lines = client.getInputStream().bufferedReader()
        val path = lines.readLine()?.split(' ')?.getOrNull(1) ?: return
        while (!lines.readLine().isNullOrEmpty()) Unit
        var status = "200 OK"
        var type = "text/html"
        var body = ByteArray(0)
        when {
            path == "/" -> body = page().toByteArray()
            !path.startsWith("/api/albums/") -> status = "404 Not Found"
            else -> {
                requests.add(path)
                Thread.sleep(SERVER_MS)
                type = "image/png"
                if (path.contains("/albums/$MISSING/")) status = "404 Not Found" else body = PNG
            }
        }
        val head = "HTTP/1.1 $status\r\nContent-Type: $type\r\nContent-Length: ${body.size}\r\n" +
            "Cache-Control: private, max-age=86400\r\nConnection: close\r\n\r\n"
        client.getOutputStream().run {
            write(head.toByteArray() + body)
            flush()
        }
    }

    private fun page() = "<script>var loaded = 0, failed = 0</script>" + (1..COUNT).joinToString("") {
        "<img onload='loaded++' onerror='failed++' src='/api/albums/$it/cover?size=256&v=1'>"
    }

    private companion object {
        const val COUNT = 60
        const val MISSING = 7
        const val SERVER_MS = 200L
        /** One pixel. */
        val PNG: ByteArray = java.util.Base64.getDecoder().decode(
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
        )
    }
}
