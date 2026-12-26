package io.github.jeansy91.fjolka

import io.github.jeansy91.fjolka.bridge.PageMessage
import io.github.jeansy91.fjolka.update.AppUpdater
import io.github.jeansy91.fjolka.update.UpdateRules
import io.github.jeansy91.fjolka.update.UpdateStore
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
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

    private val quiet = UpdateRules.Situation(
        autoUpdate = true, allowed = true, playing = false, playedAgoMs = null,
        visible = false, hiddenAgoMs = null, car = false, heldBack = false,
    )

    private val phone = object : AppUpdater.Phone {
        var situation = quiet
        var metered = false
        var visible = false
        var inside: Pair<String, Long>? = "app" to 2L
        var beforeCommit: () -> Unit = {}
        val asked = mutableListOf<Boolean>()
        var commits = 0
        override val packageName = "app"
        override fun allowed() = situation.allowed
        override fun metered() = metered
        override fun visible() = visible
        override fun situation(autoUpdate: Boolean, heldBack: Boolean) =
            situation.copy(autoUpdate = autoUpdate, heldBack = heldBack)
        override fun inspect(apk: File) = inside
        override fun prepare(apk: File, ask: Boolean): () -> Unit {
            asked.add(ask)
            return { commits++ }
        }
        override fun secure(done: () -> Unit) {
            beforeCommit()
            done()
        }
    }

    private var now = 100_000_000L
    // How far the clock moves each time it is read.
    private var tick = 0L
    private val events = mutableListOf<String>()
    private val content = "the new app".repeat(100)
    private val dir get() = File(app.context.cacheDir, "update")

    private fun updater(enabled: Boolean = true) = AppUpdater(
        app.prefs, Fjolka.api(app.context), UpdateStore(dir), phone,
        AppUpdater.Config(enabled, 1, "1.0") { now.also { now += tick } }, { it.run() }, { it() }, { events.add("later") },
    ) { println(it) }

    private fun sha(text: String) =
        MessageDigest.getInstance("SHA-256").digest(text.toByteArray()).joinToString("") { "%02x".format(it) }

    private fun offer(code: Long = 2, size: Long = content.length.toLong(), sha256: String = sha(content), body: String = content) {
        app.answers["/api/app/android"] = """{"versionCode":$code,"versionName":"2.0","size":$size,"sha256":"$sha256"}"""
        app.answers["/api/app/android/apk"] = body
    }

    private val AppUpdater.status get() = message().getString("status")
    private fun downloads() = app.seen.count { it.path == "/api/app/android/apk" }
    private fun checks() = app.seen.count { it.path == "/api/app/android" }
    private fun files() = dir.list().orEmpty().filter { it.startsWith("update.apk") }

    @Test
    fun theRulesForInstallingByItself() {
        assertNull(UpdateRules.againstInstalling(quiet))
        assertNull(UpdateRules.againstInstalling(quiet.copy(playedAgoMs = UpdateRules.QUIET_MS, hiddenAgoMs = UpdateRules.QUIET_MS)))
        listOf(
            quiet.copy(autoUpdate = false), quiet.copy(allowed = false), quiet.copy(playing = true),
            quiet.copy(playedAgoMs = 1000), quiet.copy(visible = true), quiet.copy(hiddenAgoMs = 1000),
            quiet.copy(car = true), quiet.copy(heldBack = true),
        ).forEach { assertNotNull("$it", UpdateRules.againstInstalling(it)) }
        assertEquals(
            listOf(UpdateRules.Against.PLAYED, UpdateRules.Against.SHOWN, UpdateRules.Against.CAR),
            UpdateRules.Against.entries.filter { it.again },
        )
        assertTrue(UpdateRules.mayDownload(asked = true, autoUpdate = false, metered = true))
        assertFalse(UpdateRules.mayDownload(asked = false, autoUpdate = true, metered = true))
        assertFalse(UpdateRules.mayDownload(asked = false, autoUpdate = false, metered = false))
    }

    @Test
    fun aNewerVersionIsFetchedAndInstalledWhenQuiet() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        assertEquals("ready", updater.status)
        assertEquals("2.0", updater.message().getString("newVersion"))
        assertEquals("fjolka_session=secret", app.seen.last().cookie)
        updater.installIfQuiet()
        assertEquals(1, phone.commits)
        assertEquals(listOf(false), phone.asked)
        // The next process knows it without asking again, and fetches nothing twice.
        val again = updater()
        assertEquals("ready", again.status)
        again.check(AppUpdater.Why.ASKED)
        assertEquals(1, downloads())
    }

    @Test
    fun aChangeWhileWritingStopsTheCommit() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        phone.beforeCommit = { phone.situation = quiet.copy(playing = true) }
        updater.installIfQuiet()
        assertEquals(0, phone.commits)
        // Asked for, it goes ahead.
        updater.install()
        assertEquals(1, phone.commits)
    }

    private val passing = listOf(quiet.copy(playedAgoMs = 1000), quiet.copy(hiddenAgoMs = 1000), quiet.copy(car = true))

    private fun AppUpdater.tryQuietly() = installIfQuiet { events.add("done") }

    @Test
    fun aPassingReasonPlansAnotherTry() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        for (situation in passing) {
            // Before preparing, and again right before the commit.
            for (whileWriting in listOf(false, true)) {
                events.clear()
                phone.situation = if (whileWriting) quiet else situation
                phone.beforeCommit = { phone.situation = situation }
                updater.tryQuietly()
                assertEquals("$situation", listOf("done", "later"), events)
            }
        }
        assertEquals(0, phone.commits)
    }

    @Test
    fun otherReasonsPlanNothing() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        fun nothingPlanned(of: AppUpdater = updater) {
            events.clear()
            of.tryQuietly()
            assertEquals(listOf("done"), events)
        }
        for (situation in listOf(quiet.copy(allowed = false), quiet.copy(playing = true), quiet.copy(visible = true))) {
            phone.situation = situation
            nothingPlanned()
            phone.situation = quiet
            phone.beforeCommit = { phone.situation = situation }
            nothingPlanned()
            phone.beforeCommit = {}
        }
        phone.situation = quiet.copy(car = true)
        app.prefs.autoUpdate = false
        nothingPlanned()
        app.prefs.autoUpdate = true
        app.prefs.updateHoldUntil = now + 1
        nothingPlanned()
        app.prefs.updateHoldUntil = 0
        app.prefs.updateAsk = true
        nothingPlanned()
        app.prefs.updateAsk = false
        nothingPlanned(updater(enabled = false))
        assertEquals(0, phone.commits)
    }

    @Test
    fun aDebugBuildDoesNothing() {
        offer()
        val updater = updater(enabled = false)
        updater.check(AppUpdater.Why.ASKED)
        updater.install()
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
        updater.install()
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
            updater.install()
            assertEquals("failed", updater.status)
        }
        assertEquals(0, phone.commits)
        assertTrue(phone.asked.isEmpty())
    }

    @Test
    fun onMobileDataOnlyWhenAskedFor() {
        phone.metered = true
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        assertEquals("ready", updater.status)
        updater.installIfQuiet()
        assertEquals(0, downloads())
        updater.install()
        assertEquals(1, downloads())
        assertEquals(1, phone.commits)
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
    fun aQuestionWaitsForTheAppAndANoCountsForADay() {
        offer()
        val updater = updater()
        updater.check(AppUpdater.Why.OPENED)
        updater.installIfQuiet()
        assertFalse(updater.needsUser())
        updater.installIfQuiet()
        assertEquals(1, phone.commits)
        phone.visible = true
        updater.shown()
        assertEquals(listOf(false, true), phone.asked)
        assertTrue(updater.needsUser())
        updater.finished(success = false, declined = true)
        phone.visible = false
        updater.installIfQuiet()
        updater.shown()
        assertEquals(2, phone.commits)
        now += AppUpdater.HOLD_MS
        updater.installIfQuiet()
        assertEquals(3, phone.commits)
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
        assertFalse(updater.message().has("progress"))
    }

    @Test
    fun thePagesMessages() {
        assertEquals(PageMessage.App(false), PageMessage.parse("""{"type":"app","autoUpdate":false}"""))
        for (action in PageMessage.Update.Action.entries) {
            assertEquals(
                PageMessage.Update(action),
                PageMessage.parse("""{"type":"update","action":"${action.name.lowercase()}"}"""),
            )
        }
        assertNull(PageMessage.parse("""{"type":"update","action":"remove"}"""))
        assertNull(PageMessage.parse("""{"type":"app"}"""))
    }
}
