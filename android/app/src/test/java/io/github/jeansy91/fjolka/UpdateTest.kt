package io.github.jeansy91.fjolka

import android.app.job.JobInfo
import android.app.job.JobScheduler
import android.content.ComponentName
import android.content.pm.PackageManager
import io.github.jeansy91.fjolka.bridge.PageMessage
import io.github.jeansy91.fjolka.update.AppUpdater
import io.github.jeansy91.fjolka.update.OldUpdater
import mockwebserver3.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import java.io.File

@RunWith(RobolectricTestRunner::class)
class UpdateTest {
    @get:Rule
    val app = Harness()

    private var now = 100_000_000L
    private val opened = mutableListOf<String>()
    private var browser = true

    private fun updater(enabled: Boolean = true, installed: Long = 1) = AppUpdater(
        app.prefs, Fjolka.api(app.context), AppUpdater.Config(enabled, installed, "1.0") { now },
        { it.run() }, { it() },
    ) { println(it) }

    private fun AppUpdater.open() = download {
        opened.add(it)
        browser
    }

    private fun offer(code: Long = 2, link: String = "/api/app/android/apk?token=abc.def") {
        app.answers["/api/app/android"] = """{"versionCode":$code,"versionName":"2.0","size":5,"sha256":"00"}"""
        app.answers["/api/app/android/link"] = """{"url":"$link"}"""
    }

    private val AppUpdater.status get() = message().getString("status")
    private val AppUpdater.newVersion get() = message().optString("newVersion")
    private fun checks() = app.seen.count { it.path == "/api/app/android" }
    private fun links() = app.seen.count { it.path == "/api/app/android/link" }

    @Test
    fun aNewerVersionIsNoticedAndRemembered() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        assertEquals("ready", updater.status)
        assertEquals("2.0", updater.newVersion)
        assertEquals("browser", updater.message().getString("updates"))
        assertEquals("fjolka_session=secret", app.seen.last().cookie)
        // The next process knows it without asking, and nothing was fetched.
        val again = updater()
        assertEquals("ready", again.status)
        assertEquals("2.0", again.newVersion)
        assertEquals(listOf("/api/app/android"), app.seen.map { it.path })
    }

    @Test
    fun afterTheUpdateTheAppIsCurrent() {
        offer()
        updater().check(AppUpdater.Why.OPENED)
        val updated = updater(installed = 2)
        assertEquals("current", updated.status)
        assertFalse(updated.message().has("newVersion"))
        assertEquals(0, app.prefs.updateCode)
    }

    @Test
    fun theDownloadGoesToTheBrowser() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        updater.open()
        assertEquals(listOf("${app.origin}/api/app/android/apk?token=abc.def"), opened)
        assertEquals("POST", app.seen.last().method)
        assertEquals("fjolka_session=secret", app.seen.last().cookie)
        assertEquals("ready", updater.status)
        // The app fetches no APK itself.
        assertTrue(app.seen.none { it.path.startsWith("/api/app/android/apk") })
    }

    @Test
    fun nothingThatCouldOpenItIsSaidAndCanBeTriedAgain() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        val told = mutableListOf<String>()
        updater.onChanged = { told.add(updater.status) }
        browser = false
        updater.open()
        assertEquals("failed", updater.status)
        assertEquals("2.0", updater.newVersion)
        browser = true
        updater.open()
        assertEquals("ready", updater.status)
        assertEquals(2, opened.size)
        assertEquals(listOf("failed", "ready"), told)
    }

    @Test
    fun aFailedRequestForTheLinkIsSaid() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        for (status in listOf(401, 404, 500)) {
            app.handler = { if (it.url.encodedPath.endsWith("/link")) MockResponse.Builder().code(status).build() else null }
            updater.open()
            assertEquals("failed", updater.status)
            assertEquals("2.0", updater.newVersion)
        }
        assertTrue(opened.isEmpty())
    }

    @Test
    fun onlyAnAddressOfTheApkOnTheServerIsOpened() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        for (link in listOf(
            "https://evil.example/fjolka.apk", "//evil.example/api/app/android/apk?token=a", "@evil.example/a",
            ".evil.example/api/app/android/apk?token=a", "/api/other?token=a", "", "intent://x",
        )) {
            offer(link = link)
            updater.open()
            assertEquals(link, "failed", updater.status)
        }
        assertTrue(opened.isEmpty())
    }

    @Test
    fun withoutANewerVersionThereIsNothingToDownload() {
        offer(code = 1)
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        updater.open()
        assertEquals("current", updater.status)
        assertEquals(0, links())
    }

    @Test
    fun aDebugBuildDoesNothing() {
        offer()
        val updater = updater(enabled = false)
        updater.check(AppUpdater.Why.ASKED)
        updater.open()
        assertEquals("off", updater.status)
        assertEquals(0, checks())
    }

    @Test
    fun aServerWithoutAnAppMeansOff() {
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        assertEquals("off", updater.status)
        assertEquals("off", updater().status)
    }

    @Test
    fun beforeTheSignInNothingFailsAndItIsTriedAgain() {
        offer()
        app.status = 401
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        assertEquals("current", updater.status)
        app.status = 200
        updater.check(AppUpdater.Why.OPENED)
        assertEquals("ready", updater.status)
    }

    @Test
    fun offlineFailsAndIsTriedAgain() {
        app.status = 503
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        assertEquals("failed", updater.status)
        app.status = 200
        app.server.close()
        updater.check(AppUpdater.Why.OPENED)
        assertEquals("failed", updater.status)
    }

    @Test
    fun aKnownVersionStaysWhenACheckFails() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        app.status = 503
        updater.check(AppUpdater.Why.ASKED)
        assertEquals("ready", updater.status)
        assertEquals("2.0", updater.newVersion)
    }

    @Test
    fun theSameOrAnOlderVersionIsNoUpdate() {
        for (code in listOf(1L, 0L)) {
            offer(code = code)
            val updater = updater()
            updater.check(AppUpdater.Why.ASKED)
            assertEquals(if (code == 1L) "current" else "failed", updater.status)
        }
    }

    @Test
    fun openingAsksOnlyEveryFewHours() {
        offer(code = 1)
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        updater.check(AppUpdater.Why.OPENED)
        assertEquals(1, checks())
        now += AppUpdater.CHECK_EVERY_MS
        updater.check(AppUpdater.Why.OPENED)
        updater.check(AppUpdater.Why.ASKED)
        assertEquals(3, checks())
    }

    @Test
    fun anotherServerForgetsTheVersion() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        updater.discard()
        assertEquals("current", updater.status)
        assertEquals("", updater.newVersion)
        assertEquals("current", updater().status)
    }

    @Test
    fun whatTheOldUpdaterLeftIsRemovedOnce() {
        val apk = File(app.context.cacheDir, "update/update.apk").apply {
            parentFile!!.mkdirs()
            writeText("old")
        }
        val store = app.context.getSharedPreferences("fjolka", 0)
        store.edit().putBoolean("autoUpdate", false).putBoolean("updateAsk", true).putLong("updateHoldUntil", 5).commit()
        val scheduler = app.context.getSystemService(JobScheduler::class.java)
        fun job(id: Int) = JobInfo.Builder(id, ComponentName(app.context, "gone.UpdateJob")).setMinimumLatency(1000).build()
        (OldUpdater.JOBS + 10).forEach { scheduler.schedule(job(it)) }

        OldUpdater.remove(app.context, app.prefs) { it.run() }
        assertFalse(apk.parentFile!!.exists())
        assertEquals(listOf(10), scheduler.allPendingJobs.map { it.id })
        assertTrue(listOf("autoUpdate", "updateAsk", "updateHoldUntil").none(store::contains))

        apk.parentFile!!.mkdirs()
        apk.writeText("mine")
        OldUpdater.remove(app.context, app.prefs) { it.run() }
        assertTrue(apk.exists())
    }

    @Test
    fun theAppAsksForNoRightToInstall() {
        val asked = app.context.packageManager
            .getPackageInfo(app.context.packageName, PackageManager.GET_PERMISSIONS)
            .requestedPermissions.orEmpty().toList()
        assertTrue("$asked", "android.permission.INTERNET" in asked)
        assertTrue("$asked", asked.none { "INSTALL" in it || "UPDATE_PACKAGES" in it })
    }

    @Test
    fun thePagesMessages() {
        for (action in PageMessage.Update.Action.entries) {
            assertEquals(
                PageMessage.Update(action),
                PageMessage.parse("""{"type":"update","action":"${action.name.lowercase()}"}"""),
            )
        }
        // What a page for the old updater still sends.
        for (old in listOf("""{"type":"update","action":"allow"}""", """{"type":"update","action":"install"}""", """{"type":"app","autoUpdate":false}""")) {
            assertNull(PageMessage.parse(old))
        }
    }
}
