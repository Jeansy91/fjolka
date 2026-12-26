package io.github.jeansy91.fjolka.ui

import android.content.ComponentName
import android.content.Context
import android.content.pm.PackageManager
import android.os.Build
import android.util.Log

/** The launcher icon in the theme's colours: an activity-alias per theme, one of them enabled. */
object AppIcon {
    // The manifest enables nordlicht's, which has the activity's old name.
    private const val DEFAULT = "nordlicht"
    private val aliases = mapOf(DEFAULT to "MainActivity", "glut" to "GlutIcon", "fjord" to "FjordIcon")

    /** Shows the icon of `theme`; null or unknown: leaves it as it is. */
    fun apply(context: Context, theme: String?) {
        if (theme !in aliases) return
        try {
            val packages = context.packageManager
            val changes = aliases.mapNotNull { (name, alias) ->
                val component = ComponentName(context, "io.github.jeansy91.fjolka.ui.$alias")
                val enabled = when (packages.getComponentEnabledSetting(component)) {
                    PackageManager.COMPONENT_ENABLED_STATE_DEFAULT -> name == DEFAULT
                    PackageManager.COMPONENT_ENABLED_STATE_ENABLED -> true
                    else -> false
                }
                if (enabled == (name == theme)) null else component to (name == theme)
            }
            if (changes.isNotEmpty()) set(packages, changes)
        } catch (e: Exception) {
            // Some vendors refuse; the old icon stays then.
            Log.w("AppIcon", "could not change the launcher icon", e)
        }
    }

    private fun set(packages: PackageManager, changes: List<Pair<ComponentName, Boolean>>) {
        fun state(enabled: Boolean) =
            if (enabled) PackageManager.COMPONENT_ENABLED_STATE_ENABLED else PackageManager.COMPONENT_ENABLED_STATE_DISABLED
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            // All at once.
            packages.setComponentEnabledSettings(
                changes.map { (component, enabled) ->
                    PackageManager.ComponentEnabledSetting(component, state(enabled), PackageManager.DONT_KILL_APP)
                },
            )
        } else {
            // The new one first: there is never a moment without a launcher entry.
            changes.sortedByDescending { it.second }.forEach { (component, enabled) ->
                packages.setComponentEnabledSetting(component, state(enabled), PackageManager.DONT_KILL_APP)
            }
        }
    }
}
