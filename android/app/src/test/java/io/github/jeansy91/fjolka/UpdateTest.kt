package io.github.jeansy91.fjolka

import android.app.job.JobInfo
import android.app.job.JobScheduler
import android.content.ComponentName
import io.github.jeansy91.fjolka.bridge.PageMessage
import io.github.jeansy91.fjolka.downloads.DownloadJob
import io.github.jeansy91.fjolka.update.AppUpdater
import io.github.jeansy91.fjolka.update.OldUpdater
import io.github.jeansy91.fjolka.update.UpdateStore
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import java.io.File
import java.security.MessageDigest

@RunWith(RobolectricTestRunner::class)
class UpdateTest {
    @get:Rule
    val app = Harness()

    private val phone = object : AppUpdater.Phone {
        var allowed = true
        var metered = false
        var visible = true
        var inside: Pair<String, Long>? = "app" to 2L
        var prepared = 0
        var commits = 0
        var secured = 0
        var commit: () -> Unit = {}
        override val packageName = "app"
        override fun allowed() = allowed
        override fun metered() = metered
        override fun visible() = visible
        override fun inspect(apk: File) = inside
        override fun prepare(apk: File): () -> Unit {
            prepared++
            return { commit(); commits++ }
        }
        override fun secure(done: () -> Unit) {
            secured++
            done()
        }
    }

    private var now = 100_000_000L
    // How far the clock moves each time it is read.
    private var tick = 0L
    private var allowAsked = 0
    private val content = "the new app".repeat(100)
    private val dir get() = File(app.context.cacheDir, "update")

    private fun updater(enabled: Boolean = true) = AppUpdater(
        app.prefs, Fjolka.api(app.context), UpdateStore(dir), phone,
        AppUpdater.Config(enabled, 1, "1.0") { now.also { now += tick } }, { it.run() }, { it() },
    ) { println(it) }

    private fun sha(text: String) =
        MessageDigest.getInstance("SHA-256").digest(text.toByteArray()).joinToString("") { "%02x".format(it) }

    private fun offer(code: Long = 2, size: Long = content.length.toLong(), sha256: String = sha(content), body: String = content) {
        app.answers["/api/app/android"] = """{"versionCode":$code,"versionName":"2.0","size":$size,"sha256":"$sha256"}"""
        app.answers["/api/app/android/apk"] = body
    }

    private fun AppUpdater.tap() = install { allowAsked++ }
    private val AppUpdater.newVersion get() = message().optString("newVersion")
    private val AppUpdater.status get() = message().getString("status")
    private fun downloads() = app.seen.count { it.path == "/api/app/android/apk" }
    private fun checks() = app.seen.count { it.path == "/api/app/android" }
    private fun files() = dir.list().orEmpty().filter { it.startsWith("update.apk") }

    @Test
    fun nothingIsInstalledWithoutATap() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        updater.shown()
        updater.check(AppUpdater.Why.ASKED)
        now += 100 * AppUpdater.CHECK_EVERY_MS
        updater().shown()
        assertEquals("ready", updater.status)
        assertEquals("2.0", updater.newVersion)
        assertEquals("fjolka_session=secret", app.seen.last { it.path == "/api/app/android" }.cookie)
        assertEquals(0, phone.prepared)
        assertEquals(0, phone.commits)
    }

    @Test
    fun aTapInstallsWhatWasFetchedBefore() {
        offer()
        updater().check(AppUpdater.Why.OPENED)
        // The next process knows it without asking again, and fetches nothing twice.
        val updater = updater()
        assertEquals("ready", updater.status)
        updater.tap()
        assertEquals(1, phone.secured)
        assertEquals(1, phone.commits)
        assertEquals(1, downloads())
    }

    @Test
    fun aTapWithoutTheRightToInstallLeadsToTheSetting() {
        offer()
        phone.allowed = false
        phone.metered = true
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        updater.tap()
        assertEquals(1, allowAsked)
        assertEquals("ready", updater.status)
        assertFalse(updater.message().getBoolean("allowed"))
        assertEquals(0, downloads())
        assertEquals(0, phone.prepared)
        // Allowed there, nothing happens by itself: it takes another tap.
        phone.allowed = true
        updater.shown()
        assertEquals(0, phone.commits)
        updater.tap()
        assertEquals(1, phone.commits)
        assertEquals(1, allowAsked)
    }

    @Test
    fun aDeclinedDialogLeavesTheUpdateThere() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        updater.tap()
        assertTrue(updater.needsUser())
        updater.finished(success = false, declined = true)
        assertEquals("ready", updater.status)
        assertEquals("2.0", updater.newVersion)
        updater.shown()
        assertEquals(1, phone.commits)
        updater.tap()
        assertEquals(2, phone.commits)
    }

    @Test
    fun offTheScreenThereIsNoDialogAndTheNextTapWorks() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        updater.tap()
        phone.visible = false
        assertFalse(updater.needsUser())
        phone.visible = true
        updater.shown()
        assertEquals("ready", updater.status)
        assertEquals(1, phone.commits)
        updater.tap()
        assertEquals(2, phone.commits)
    }

    @Test
    fun aRefusedInstallationSaysSoAndCanBeTriedAgain() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        phone.commit = { throw SecurityException() }
        updater.tap()
        assertEquals("failed", updater.status)
        assertEquals("2.0", updater.newVersion)
        phone.commit = {}
        updater.tap()
        assertEquals(1, phone.commits)
        updater.finished(success = false, declined = false)
        assertEquals("failed", updater.status)
        assertEquals("2.0", updater.newVersion)
    }

    @Test
    fun aDebugBuildDoesNothing() {
        offer()
        val updater = updater(enabled = false)
        updater.check(AppUpdater.Why.ASKED)
        updater.tap()
        assertEquals("off", updater.status)
        assertEquals(0, allowAsked)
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
    fun theSameOrAnOlderVersionIsNotFetched() {
        for (code in listOf(1L, 0L)) {
            offer(code = code)
            val updater = updater()
            updater.check(AppUpdater.Why.ASKED)
            assertEquals(if (code == 1L) "current" else "failed", updater.status)
        }
        assertEquals(0, downloads())
    }

    private fun rejected(expectDownload: Int) {
        val updater = updater()
        updater.check(AppUpdater.Why.ASKED)
        assertEquals("failed", updater.status)
        assertEquals(emptyList<String>(), files())
        assertEquals(expectDownload, downloads())
        updater.tap()
        assertEquals(0, phone.commits)
    }

    @Test
    fun aWrongChecksumLeavesNothing() {
        offer(sha256 = sha("something else"))
        rejected(1)
    }

    @Test
    fun moreThanAnnouncedLeavesNothing() {
        offer(size = 10)
        rejected(1)
    }

    @Test
    fun aCutOffFileLeavesNothing() {
        offer(body = content.take(20))
        rejected(1)
    }

    @Test
    fun aHugeFileIsNotAskedFor() {
        offer(size = 101L * 1024 * 1024)
        rejected(0)
    }

    @Test
    fun anotherPackageOrVersionInTheFileIsNotInstalled() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.ASKED)
        for (inside in listOf("other" to 2L, "app" to 1L, null)) {
            phone.inside = inside
            updater.tap()
            assertEquals("failed", updater.status)
        }
        assertEquals(0, phone.commits)
        assertEquals(0, phone.prepared)
    }

    @Test
    fun onMobileDataOnlyWhenTapped() {
        phone.metered = true
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        updater.shown()
        assertEquals("ready", updater.status)
        assertEquals(0, downloads())
        updater.tap()
        assertEquals(1, downloads())
        assertEquals(1, phone.commits)
    }

    @Test
    fun checkingByHandFetchesOnMobileDataToo() {
        phone.metered = true
        offer()
        updater().check(AppUpdater.Why.ASKED)
        assertEquals(1, downloads())
        assertEquals(0, phone.commits)
    }

    @Test
    fun whatMobileDataLeftIsFetchedOnAnOpenNetwork() {
        phone.metered = true
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        phone.metered = false
        // Without waiting the hours between two looks.
        updater.check(AppUpdater.Why.OPENED)
        assertEquals(1, downloads())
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
    fun anotherServerDiscardsTheDownload() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        updater.discard()
        assertEquals("current", updater.status)
        assertEquals(emptyList<String>(), files())
    }

    // Several times the buffer of the download.
    private val large = "the new app".repeat(30_000)

    private fun offerLarge(sha256: String = sha(large)) = offer(size = large.length.toLong(), sha256 = sha256, body = large)

    /** How much was there at each message of a download that said so. */
    private fun AppUpdater.loaded(): List<Long> {
        val seen = mutableListOf<Long>()
        onChanged = {
            val message = message()
            message.optJSONObject("progress")?.let {
                assertEquals("downloading", message.getString("status"))
                assertEquals(large.length.toLong(), it.getLong("size"))
                seen.add(it.getLong("loaded"))
            }
        }
        check(AppUpdater.Why.ASKED)
        return seen
    }

    @Test
    fun aDownloadSaysHowFarItIs() {
        offerLarge()
        tick = AppUpdater.PROGRESS_EVERY_MS
        val updater = updater()
        val loaded = updater.loaded()
        assertEquals(0L, loaded.first())
        assertEquals(large.length.toLong(), loaded.last())
        assertTrue("$loaded", loaded.size > 2)
        assertEquals(loaded.sorted().distinct(), loaded)
        assertEquals("ready", updater.status)
        assertFalse(updater.message().has("progress"))
    }

    @Test
    fun progressIsNotToldMoreOftenThanEveryHalfSecond() {
        offerLarge()
        // The clock stands still: only the start is told.
        assertEquals(listOf(0L), updater().loaded())
    }

    @Test
    fun aClockSetBackDoesNotSilenceTheProgress() {
        offerLarge()
        tick = -1
        val loaded = updater().loaded()
        assertTrue("$loaded", loaded.size > 2)
    }

    @Test
    fun aFailedDownloadLeavesNoProgress() {
        offerLarge(sha256 = sha("something else"))
        tick = AppUpdater.PROGRESS_EVERY_MS
        val updater = updater()
        assertTrue(updater.loaded().size > 2)
        assertEquals("failed", updater.status)
        // Still named, to try it again.
        assertEquals("2.0", updater.newVersion)
        assertFalse(updater.message().has("progress"))
    }

    @Test
    fun theAppSaysThatItInstallsOnATap() {
        val message = updater().message()
        assertEquals("tap", message.getString("updates"))
        assertTrue(message.getBoolean("castSearch"))
        assertFalse(message.has("autoUpdate"))
    }

    @Test
    fun whatTheSelfInstallingUpdaterLeftIsRemovedOnce() {
        val scheduler = app.context.getSystemService(JobScheduler::class.java)!!
        fun schedule(id: Int) = scheduler.schedule(
            JobInfo.Builder(id, ComponentName(app.context, DownloadJob::class.java)).setMinimumLatency(1000).build(),
        )
        fun jobs() = scheduler.allPendingJobs.map { it.id }.sorted()
        val store = app.context.getSharedPreferences("fjolka", 0)
        store.edit().putBoolean("autoUpdate", true).putBoolean("updateAsk", true).putLong("updateHoldUntil", 5).commit()
        (OldUpdater.JOBS + DownloadJob.DOWNLOAD).forEach(::schedule)
        OldUpdater.remove(app.context, app.prefs)
        assertEquals(listOf(DownloadJob.DOWNLOAD), jobs())
        assertTrue(listOf("autoUpdate", "updateAsk", "updateHoldUntil").none(store::contains))
        schedule(OldUpdater.JOBS.first())
        OldUpdater.remove(app.context, app.prefs)
        assertEquals(listOf(OldUpdater.JOBS.first(), DownloadJob.DOWNLOAD), jobs())
    }

    @Test
    fun thePagesMessages() {
        // What an older server's page still sends says nothing anymore.
        assertNull(PageMessage.parse("""{"type":"app","autoUpdate":false}"""))
        for (action in PageMessage.Update.Action.entries) {
            assertEquals(
                PageMessage.Update(action),
                PageMessage.parse("""{"type":"update","action":"${action.name.lowercase()}"}"""),
            )
        }
        assertNull(PageMessage.parse("""{"type":"update","action":"remove"}"""))
    }
}
