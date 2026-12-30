package io.github.jeansy91.fjolka.output

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.content.pm.ResolveInfo
import android.media.MediaRouter2
import android.os.Build
import android.provider.Settings

/**
 * Android's own dialog for where the sound goes, found the way
 * androidx.mediarouter's SystemOutputSwitcherDialogController does it. The
 * intents it resolves are in the manifest's `queries`.
 */
object OutputPicker {
    private const val SYSTEM_UI = "com.android.systemui"
    private const val DIALOG_ACTION = "com.android.systemui.action.LAUNCH_MEDIA_OUTPUT_DIALOG"
    private const val PANEL_ACTION = "com.android.settings.panel.action.MEDIA_OUTPUT"
    private const val PANEL_PACKAGE = "com.android.settings.panel.extra.PACKAGE_NAME"

    /** The switcher, or else the Bluetooth settings; false if neither could be opened. */
    fun show(activity: Activity): Boolean {
        val shown = try {
            switcher(activity)
        } catch (_: RuntimeException) {
            false
        }
        return shown || bluetoothSettings(activity)
    }

    private fun switcher(activity: Activity): Boolean = when {
        Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE ->
            MediaRouter2.getInstance(activity).showSystemOutputSwitcher()
        // Some devices with Android 12 or 13 still have the panel of 11.
        Build.VERSION.SDK_INT >= Build.VERSION_CODES.S -> dialog(activity) || panel(activity)
        Build.VERSION.SDK_INT == Build.VERSION_CODES.R -> panel(activity)
        else -> false
    }

    @Suppress("DEPRECATION") // the flags as a number: the replacement needs Android 13
    private fun dialog(activity: Activity): Boolean {
        val intent = Intent(DIALOG_ACTION).setPackage(SYSTEM_UI).putExtra("package_name", activity.packageName)
        if (activity.packageManager.queryBroadcastReceivers(intent, 0).none { systemApp(it) != null }) return false
        activity.sendBroadcast(intent)
        return true
    }

    @Suppress("DEPRECATION")
    private fun panel(activity: Activity): Boolean {
        val intent = Intent(PANEL_ACTION)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            .putExtra(PANEL_PACKAGE, activity.packageName)
        val app = activity.packageManager.queryIntentActivities(intent, 0).firstNotNullOfOrNull(::systemApp) ?: return false
        activity.startActivity(intent.setPackage(app.packageName))
        return true
    }

    // Another app could claim the action too.
    private fun systemApp(found: ResolveInfo): ApplicationInfo? = found.activityInfo?.applicationInfo?.takeIf {
        it.flags and (ApplicationInfo.FLAG_SYSTEM or ApplicationInfo.FLAG_UPDATED_SYSTEM_APP) != 0
    }

    private fun bluetoothSettings(activity: Activity): Boolean = try {
        activity.startActivity(Intent(Settings.ACTION_BLUETOOTH_SETTINGS))
        true
    } catch (_: ActivityNotFoundException) {
        // No such setting on this device.
        false
    }
}
