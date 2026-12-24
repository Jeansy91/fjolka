package io.github.jeansy91.fjolka.update

import android.app.job.JobInfo
import android.app.job.JobParameters
import android.app.job.JobScheduler
import android.app.job.JobService
import android.content.ComponentName
import android.content.Context
import io.github.jeansy91.fjolka.Fjolka

/** The daily look at the server, and a try to install shortly after the app went quiet. */
class UpdateJob : JobService() {
    override fun onStartJob(params: JobParameters): Boolean {
        val updater = Fjolka.updater(this)
        fun install() = updater.installIfQuiet { jobFinished(params, false) }
        // The soon one installs what is there; only the daily one asks the server.
        if (params.jobId == SOON) install() else updater.check(AppUpdater.Why.JOB, ::install)
        return true
    }

    override fun onStopJob(params: JobParameters): Boolean = false

    companion object {
        const val DAILY = 1
        const val SOON = 2
        private const val DAY_MS = 24 * 3_600_000L

        /** Not persisted over reboots (that needs a permission): planned again when the app runs. */
        fun daily(context: Context) {
            val scheduler = context.getSystemService(JobScheduler::class.java) ?: return
            if (scheduler.getPendingJob(DAILY) != null) return
            scheduler.schedule(
                builder(context, DAILY).setPeriodic(DAY_MS).setRequiredNetworkType(JobInfo.NETWORK_TYPE_UNMETERED).build(),
            )
        }

        /** Once, after the quiet time an installation asks for. */
        fun soon(context: Context) {
            val scheduler = context.getSystemService(JobScheduler::class.java) ?: return
            val delay = UpdateRules.QUIET_MS + 10_000
            scheduler.schedule(builder(context, SOON).setMinimumLatency(delay).setOverrideDeadline(delay * 3).build())
        }

        private fun builder(context: Context, id: Int) = JobInfo.Builder(id, ComponentName(context, UpdateJob::class.java))
    }
}
