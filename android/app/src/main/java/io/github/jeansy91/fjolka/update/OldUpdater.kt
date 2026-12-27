package io.github.jeansy91.fjolka.update

import android.app.job.JobScheduler
import android.content.Context
import io.github.jeansy91.fjolka.data.Prefs
import java.io.File
import java.util.concurrent.Executor

/**
 * Versions up to 0.5 installed updates themselves. What they leave on the phone
 * is removed once: their jobs, the downloaded APK and their settings.
 */
object OldUpdater {
    // Their daily check and the try shortly after the app went quiet.
    val JOBS = listOf(1, 2)

    fun remove(context: Context, prefs: Prefs, worker: Executor) {
        if (prefs.oldUpdaterRemoved) return
        context.getSystemService(JobScheduler::class.java)?.let { scheduler -> JOBS.forEach(scheduler::cancel) }
        worker.execute {
            // Again at the next start if it could not be deleted.
            if (File(context.cacheDir, "update").deleteRecursively()) prefs.removeOldUpdaterSettings()
        }
    }
}
