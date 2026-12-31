package io.github.jeansy91.fjolka

import android.app.Activity
import android.content.ComponentName
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.ActivityInfo
import android.content.pm.ApplicationInfo
import android.media.AudioAttributes
import android.media.AudioDeviceInfo
import android.media.AudioManager
import android.os.Build
import android.os.Looper
import android.provider.Settings
import com.google.common.collect.ImmutableList
import io.github.jeansy91.fjolka.bridge.PageMessage
import io.github.jeansy91.fjolka.output.AudioOutputs
import io.github.jeansy91.fjolka.output.BluetoothOutput
import io.github.jeansy91.fjolka.output.Output
import io.github.jeansy91.fjolka.output.OutputPicker
import io.github.jeansy91.fjolka.output.audioOutputsMessage
import io.github.jeansy91.fjolka.output.bluetoothOutputs
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.shadows.AudioDeviceInfoBuilder
import org.robolectric.util.ReflectionHelpers
import java.time.Duration

@RunWith(RobolectricTestRunner::class)
class AudioOutputsTest {
    private val context = RuntimeEnvironment.getApplication()
    private val audio = shadowOf(context.getSystemService(AudioManager::class.java))
    private val sent = mutableListOf<String>()
    private val outputs = AudioOutputs(context) { sent.add(it) }

    private val empty = """{"type":"audioOutputs","bluetooth":[]}"""
    private val unnamed = """{"type":"audioOutputs","bluetooth":[{"name":"","active":false}]}"""

    // The builder can't name a device, so Android gives it the phone's model.
    private fun device(type: Int = AudioDeviceInfo.TYPE_BLUETOOTH_A2DP) = AudioDeviceInfoBuilder.newBuilder().setType(type).build()

    private fun idle() = shadowOf(Looper.getMainLooper()).idle()

    private fun output(name: String, type: Int = AudioDeviceInfo.TYPE_BLUETOOTH_A2DP, active: Boolean = false) =
        Output(type, name, active)

    @Test
    fun `only Bluetooth audio, without the call profile`() {
        val all = listOf(
            output("speaker", AudioDeviceInfo.TYPE_BUILTIN_SPEAKER),
            output("WH-1000XM5", AudioDeviceInfo.TYPE_BLUETOOTH_SCO),
            output("usb", AudioDeviceInfo.TYPE_USB_HEADSET),
            output("a2dp"),
            output("headset", AudioDeviceInfo.TYPE_BLE_HEADSET),
            output("box", AudioDeviceInfo.TYPE_BLE_SPEAKER),
            output("broadcast", AudioDeviceInfo.TYPE_BLE_BROADCAST),
            output("aid", AudioDeviceInfo.TYPE_HEARING_AID),
            output("le aid", AudioDeviceInfo.TYPE_BLE_HEARING_AID),
        )
        assertEquals(
            listOf("a2dp", "headset", "box", "broadcast", "aid", "le aid"),
            bluetoothOutputs(all, "Pixel").map { it.name },
        )
    }

    @Test
    fun `one entry per name, active if either is, at most 16`() {
        val two = listOf(output("Buds"), output("Box"), output("Buds", AudioDeviceInfo.TYPE_BLE_HEADSET, active = true))
        assertEquals(listOf(BluetoothOutput("Buds", true), BluetoothOutput("Box", false)), bluetoothOutputs(two, "Pixel"))
        assertEquals(16, bluetoothOutputs(List(20) { output("d$it") }, "Pixel").size)
    }

    @Test
    fun `names are cleaned, and the phone's model is no name`() {
        fun name(text: String) = bluetoothOutputs(listOf(output(text)), "Pixel 9").single().name
        assertEquals("Bad box", name("  Bad\u0007\u202e box\n "))
        assertEquals(100, name("n".repeat(300)).length)
        assertEquals("", name("Pixel 9"))
        assertEquals("", name("   "))
    }

    @Test
    fun `the message for the page`() {
        val message = audioOutputsMessage(listOf(BluetoothOutput("WH-1000XM5", true)))
        assertEquals("audioOutputs", message.getString("type"))
        val device = message.getJSONArray("bluetooth").getJSONObject(0)
        assertEquals("WH-1000XM5", device.getString("name"))
        assertTrue(device.getBoolean("active"))
        assertEquals(empty, audioOutputsMessage(emptyList()).toString())
    }

    @Test
    fun `a report is always sent, a refresh only with news`() {
        outputs.report()
        outputs.report()
        outputs.refresh()
        assertEquals(listOf(empty, empty), sent)
        audio.setOutputDevices(listOf(device(), device(AudioDeviceInfo.TYPE_BUILTIN_SPEAKER)))
        outputs.refresh()
        outputs.refresh()
        assertEquals(listOf(empty, empty, unnamed), sent)
    }

    @Test
    fun `changes are sent until stopped`() {
        outputs.report()
        outputs.start()
        val buds = device()
        audio.addOutputDevice(buds, true)
        idle()
        audio.removeOutputDevice(buds, true)
        idle()
        assertEquals(listOf(empty, unnamed, empty), sent)
        outputs.stop()
        audio.addOutputDevice(buds, true)
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofSeconds(1))
        assertEquals(3, sent.size)
        // Starting again catches up.
        outputs.start()
        assertEquals(unnamed, sent.last())
    }

    @Test
    fun `the routing is looked at again after a change`() {
        val buds = device()
        outputs.start()
        audio.addOutputDevice(buds, true)
        idle()
        assertEquals(unnamed, sent.last())
        val music = AudioAttributes.Builder()
            .setUsage(AudioAttributes.USAGE_MEDIA)
            .setContentType(AudioAttributes.CONTENT_TYPE_MUSIC)
            .build()
        audio.setAudioDevicesForAttributes(music, ImmutableList.of(buds))
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofSeconds(1))
        assertEquals("""{"type":"audioOutputs","bluetooth":[{"name":"","active":true}]}""", sent.last())
        outputs.stop()
    }

    @Test
    fun `the page asks for the switcher`() {
        assertEquals(PageMessage.OutputPicker, PageMessage.parse("""{"type":"outputPicker"}"""))
    }

    private fun atSdk(sdk: Int, block: () -> Unit) {
        val real = Build.VERSION.SDK_INT
        ReflectionHelpers.setStaticField(Build.VERSION::class.java, "SDK_INT", sdk)
        try {
            block()
        } finally {
            ReflectionHelpers.setStaticField(Build.VERSION::class.java, "SDK_INT", real)
        }
    }

    @Test
    fun `without a switcher the Bluetooth settings open`() {
        for (sdk in listOf(29, 30, 33)) {
            atSdk(sdk) {
                val activity = Robolectric.buildActivity(Activity::class.java).get()
                assertTrue(OutputPicker.show(activity))
                assertEquals(Settings.ACTION_BLUETOOTH_SETTINGS, shadowOf(activity).nextStartedActivity.action)
            }
        }
    }

    @Test
    fun `the panel of Android 11 opens only from a system app`() {
        val action = "com.android.settings.panel.action.MEDIA_OUTPUT"
        fun install(app: String, flags: Int) {
            val name = ComponentName(app, "Panel")
            val packages = shadowOf(context.packageManager)
            packages.addOrUpdateActivity(
                ActivityInfo().apply {
                    packageName = name.packageName
                    this.name = name.className
                    exported = true
                    applicationInfo = ApplicationInfo().apply {
                        packageName = name.packageName
                        this.flags = flags
                    }
                },
            )
            packages.addIntentFilterForActivity(name, IntentFilter(action).apply { addCategory(Intent.CATEGORY_DEFAULT) })
        }
        fun opened(): Intent {
            val activity = Robolectric.buildActivity(Activity::class.java).get()
            assertTrue(OutputPicker.show(activity))
            return shadowOf(activity).nextStartedActivity.also { assertNull(shadowOf(activity).nextStartedActivity) }
        }
        atSdk(30) {
            install("com.example.other", 0)
            assertEquals(Settings.ACTION_BLUETOOTH_SETTINGS, opened().action)
            install("com.android.settings", ApplicationInfo.FLAG_SYSTEM)
            val panel = opened()
            assertEquals(action, panel.action)
            assertEquals("com.android.settings", panel.`package`)
        }
    }
}
