package io.github.jeansy91.fjolka.update

import android.app.job.JobScheduler
import android.content.Context
import io.github.jeansy91.fjolka.data.Prefs

/**
 * Versions up to 0.5 installed updates without being asked. What they leave on
 * the phone is removed once: their jobs and the settings for it.
 */
object OldUpdater {
    // Their daily check and the try shortly after the app went quiet.
    val JOBS = listOf(1, 2)

    fun remove(context: Context, prefs: Prefs) {
        if (prefs.oldUpdaterRemoved) return
        context.getSystemService(JobScheduler::class.java)?.let { scheduler -> JOBS.forEach(scheduler::cancel) }
        prefs.removeOldUpdaterSettings()
    }
}
