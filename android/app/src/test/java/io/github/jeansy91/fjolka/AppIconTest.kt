package io.github.jeansy91.fjolka

import android.app.Application
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.provider.Settings
import androidx.test.core.app.ApplicationProvider
import io.github.jeansy91.fjolka.service.PlaybackService
import io.github.jeansy91.fjolka.ui.AppIcon
import io.github.jeansy91.fjolka.ui.WebActivity
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

/** The launcher icon of the theme, before and after Android 13 can change all aliases at once. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [32, 36])
class AppIconTest {
    @get:Rule
    val app = Harness()

    private val context: Context = ApplicationProvider.getApplicationContext()
    private val packages = context.packageManager
    private val ui = "io.github.jeansy91.fjolka.ui"

    /** The one entry the launcher shows. */
    private fun entry(): String {
        val main = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER).setPackage(context.packageName)
        val found = packages.queryIntentActivities(main, 0).single().activityInfo
        assertEquals(WebActivity::class.java.name, found.targetActivity)
        assertEquals(found.name, packages.getLaunchIntentForPackage(context.packageName)!!.component!!.className)
        return found.name
    }

    private fun settings() = listOf("MainActivity", "GlutIcon", "FjordIcon")
        .map { packages.getComponentEnabledSetting(ComponentName(context, "$ui.$it")) }

    @Test
    fun theLauncherShowsTheIconOfTheTheme() {
        assertEquals("$ui.MainActivity", entry())
        mapOf("glut" to "GlutIcon", "fjord" to "FjordIcon", "nordlicht" to "MainActivity").forEach { (theme, alias) ->
            AppIcon.apply(context, theme)
            assertEquals("$ui.$alias", entry())
        }
    }

    @Test
    fun theIconWaitsUntilTheAppIsReallyLeft() {
        // Robolectric can't connect the activity's MediaController.
        shadowOf(context as Application).declareComponentUnbindable(ComponentName(context, PlaybackService::class.java))
        val activity = Robolectric.buildActivity(WebActivity::class.java).setup()
        app.prefs.themeName = "glut"
        // Something the app opened covers it.
        activity.get().startActivity(Intent(Settings.ACTION_SETTINGS))
        activity.pause().stop()
        assertEquals("$ui.MainActivity", entry())
        activity.restart().resume().pause().stop()
        assertEquals("$ui.GlutIcon", entry())
        activity.destroy()
    }

    @Test
    fun nothingIsChangedWithoutReason() {
        val untouched = List(3) { PackageManager.COMPONENT_ENABLED_STATE_DEFAULT }
        AppIcon.apply(context, null)
        AppIcon.apply(context, "sepia")
        AppIcon.apply(context, "nordlicht")
        assertEquals(untouched, settings())
        AppIcon.apply(context, "glut")
        AppIcon.apply(context, null)
        assertEquals("$ui.GlutIcon", entry())
    }
}
