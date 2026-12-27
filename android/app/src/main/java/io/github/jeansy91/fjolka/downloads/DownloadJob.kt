package io.github.jeansy91.fjolka.downloads

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.job.JobInfo
import android.app.job.JobParameters
import android.app.job.JobScheduler
import android.app.job.JobService
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.util.Log
import androidx.annotation.RequiresApi
import androidx.core.app.NotificationCompat
import io.github.jeansy91.fjolka.Fjolka
import io.github.jeansy91.fjolka.R
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.ui.WebActivity
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Downloads go on without the app on the screen: a job that Android starts when
 * the network fits, and once a day a look at what changed on the server.
 */
class DownloadJob : JobService() {
    private val stops = mutableMapOf<Int, AtomicBoolean>()
    private val main = Handler(Looper.getMainLooper())

    override fun onStartJob(params: JobParameters): Boolean {
        val id = params.jobId
        val stop = AtomicBoolean()
        stops[id] = stop
        val tapped = Build.VERSION.SDK_INT >= 34 && params.isUserInitiatedJob
        if (tapped) notify(params, 0, 0)
        val downloads = Fjolka.downloads(this)
        val prefetcher = Fjolka.prefetcher(this)
        Thread {
            var again = false
            try {
                if (id == LISTS || id == LISTS_DAILY) {
                    again = prefetcher.lists(stop::get)
                } else if (id == DAILY) {
                    downloads.daily()
                } else {
                    again = downloads.work(stop::get) { done, total ->
                        if (tapped) main.post { if (!stop.get()) notify(params, done, total) }
                    }
                }
            } catch (e: Exception) {
                // E.g. a full disk: never worth a crash.
                Log.w("Downloads", "job failed", e)
            }
            main.post { if (!stop.get()) jobFinished(params, again) }
        }.start()
        return true
    }

    override fun onStopJob(params: JobParameters): Boolean {
        stops[params.jobId]?.set(true)
        return true
    }

    @android.annotation.SuppressLint("NewApi") // only for jobs that are user initiated
    private fun notify(params: JobParameters, done: Int, total: Int) = show(params, notification(done, total))

    @RequiresApi(34)
    private fun show(params: JobParameters, notification: Notification) =
        setNotification(params, NOTIFICATION, notification, JOB_END_NOTIFICATION_POLICY_REMOVE)

    private fun notification(done: Int, total: Int): Notification {
        getSystemService(NotificationManager::class.java).createNotificationChannel(
            NotificationChannel(CHANNEL, getString(R.string.downloads), NotificationManager.IMPORTANCE_LOW),
        )
        val open = PendingIntent.getActivity(
            this, 1, Intent(this, WebActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            PendingIntent.FLAG_IMMUTABLE,
        )
        return NotificationCompat.Builder(this, CHANNEL)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(getString(R.string.downloading))
            .setContentText(if (total > 0) resources.getQuantityString(R.plurals.downloading_count, total, done, total) else null)
            .setProgress(total, done, total == 0)
            .setContentIntent(open)
            .setOnlyAlertOnce(true)
            .setOngoing(true)
            .build()
    }

    /** The jobs as [Downloads] asks for them. */
    class Scheduler(context: Context) : Jobs {
        private val app = context.applicationContext
        private val scheduler get() = app.getSystemService(JobScheduler::class.java)

        private fun builder(id: Int) = JobInfo.Builder(id, ComponentName(app, DownloadJob::class.java))
            .setRequiredNetworkType(if (Prefs(app).wifiOnly) JobInfo.NETWORK_TYPE_UNMETERED else JobInfo.NETWORK_TYPE_ANY)

        override fun download(tapped: Boolean) {
            val jobs = scheduler ?: return
            if (tapped && Build.VERSION.SDK_INT >= 34) {
                // Only allowed while the app is on the screen.
                val planned = try {
                    jobs.schedule(builder(DOWNLOAD).setUserInitiated(true).build())
                } catch (e: RuntimeException) {
                    Log.w("Downloads", "no user initiated job", e)
                    JobScheduler.RESULT_FAILURE
                }
                if (planned == JobScheduler.RESULT_SUCCESS) return
            }
            // Planning it again would stop a waiting or running one.
            if (jobs.getPendingJob(DOWNLOAD) == null) jobs.schedule(builder(DOWNLOAD).build())
        }

        /** Not persisted over reboots (that needs a permission): planned again when the app runs. */
        override fun daily() {
            val jobs = scheduler ?: return
            val job = builder(DAILY).setPeriodic(DAY_MS).build()
            // Anew only if the kind of network changed: planning starts the day over.
            @Suppress("DEPRECATION")
            if (jobs.getPendingJob(DAILY)?.networkType != job.networkType) jobs.schedule(job)
        }

        override fun cancel() {
            scheduler?.cancel(DOWNLOAD)
        }

        override fun lists() {
            val jobs = scheduler ?: return
            fun job(id: Int) = JobInfo.Builder(id, ComponentName(app, DownloadJob::class.java))
                .setRequiredNetworkType(JobInfo.NETWORK_TYPE_UNMETERED)
            if (jobs.getPendingJob(LISTS) == null) jobs.schedule(job(LISTS).build())
            if (jobs.getPendingJob(LISTS_DAILY) == null) jobs.schedule(job(LISTS_DAILY).setPeriodic(DAY_MS).build())
        }

        override fun cancelLists() {
            scheduler?.cancel(LISTS)
            scheduler?.cancel(LISTS_DAILY)
        }
    }

    companion object {
        const val DOWNLOAD = 10
        const val DAILY = 11
        const val LISTS = 12
        const val LISTS_DAILY = 13
        private const val NOTIFICATION = 2001
        private const val CHANNEL = "downloads"
        private const val DAY_MS = 24 * 3_600_000L
    }
}
