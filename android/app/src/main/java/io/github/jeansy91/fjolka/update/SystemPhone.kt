package io.github.jeansy91.fjolka.update

import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.net.ConnectivityManager
import android.os.Build
import android.webkit.CookieManager
import androidx.core.content.pm.PackageInfoCompat
import io.github.jeansy91.fjolka.Fjolka
import java.io.File
import java.util.concurrent.Executor

/** The phone's side of [AppUpdater]: Android's installer and what is going on. */
class SystemPhone(private val app: Context, private val worker: Executor, private val main: (() -> Unit) -> Unit) :
    AppUpdater.Phone {
    override val packageName: String = app.packageName

    override fun allowed(): Boolean = app.packageManager.canRequestPackageInstalls()

    override fun metered(): Boolean = app.getSystemService(ConnectivityManager::class.java)?.isActiveNetworkMetered ?: true

    override fun visible(): Boolean = Fjolka.controller(app).visible

    override fun inspect(apk: File): Pair<String, Long>? =
        app.packageManager.getPackageArchiveInfo(apk.path, 0)?.let { it.packageName to PackageInfoCompat.getLongVersionCode(it) }

    override fun prepare(apk: File): () -> Unit {
        val installer = app.packageManager.packageInstaller
        // Left over from an earlier attempt.
        installer.mySessions.forEach {
            InstallReceiver.ignore(it.sessionId)
            runCatching { installer.abandonSession(it.sessionId) }
        }
        val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL)
        params.setAppPackageName(packageName)
        params.setSize(apk.length())
        // Never without Android's question; before 12 it always asks.
        if (Build.VERSION.SDK_INT >= 31) params.setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_REQUIRED)
        val id = installer.createSession(params)
        try {
            installer.openSession(id).use { session ->
                session.openWrite("fjolka.apk", 0, apk.length()).use { out ->
                    apk.inputStream().use { it.copyTo(out) }
                    session.fsync(out)
                }
            }
        } catch (e: Exception) {
            runCatching { installer.abandonSession(id) }
            throw e
        }
        return {
            // Explicit, and mutable: Android fills in the result.
            val result = PendingIntent.getBroadcast(
                app, id, Intent(app, InstallReceiver::class.java),
                PendingIntent.FLAG_UPDATE_CURRENT or if (Build.VERSION.SDK_INT >= 31) PendingIntent.FLAG_MUTABLE else 0,
            )
            installer.openSession(id).use { it.commit(result.intentSender) }
        }
    }

    // The installation ends the process: queue, reports and sign-in go to disk first.
    override fun secure(done: () -> Unit) {
        val controller = Fjolka.controller(app)
        controller.closing()
        CookieManager.getInstance().flush()
        worker.execute {
            controller.awaitSaved()
            controller.outbox.drain()
            main(done)
        }
    }
}
