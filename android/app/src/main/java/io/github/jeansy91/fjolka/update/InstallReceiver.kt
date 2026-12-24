package io.github.jeansy91.fjolka.update

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.util.Log
import androidx.core.content.IntentCompat
import io.github.jeansy91.fjolka.Fjolka

/** What Android's installer says; not exported, only reached by our PendingIntent. */
class InstallReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val session = intent.getIntExtra(PackageInstaller.EXTRA_SESSION_ID, -1)
        // Given up by ourselves: not the user's answer.
        if (session in ignored) return
        val updater = Fjolka.updater(context)
        val status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)
        if (status != PackageInstaller.STATUS_PENDING_USER_ACTION) {
            if (status != PackageInstaller.STATUS_SUCCESS) Log.w(AppUpdater.TAG, "installer status $status")
            updater.finished(
                success = status == PackageInstaller.STATUS_SUCCESS,
                declined = status == PackageInstaller.STATUS_FAILURE_ABORTED,
            )
            return
        }
        val dialog = IntentCompat.getParcelableExtra(intent, Intent.EXTRA_INTENT, Intent::class.java)
        if (updater.needsUser() && dialog != null) {
            context.startActivity(dialog.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        } else if (session >= 0) {
            ignore(session)
            runCatching { context.packageManager.packageInstaller.abandonSession(session) }
        }
    }

    companion object {
        private val ignored = mutableSetOf<Int>()

        fun ignore(session: Int) {
            ignored.add(session)
        }
    }
}
