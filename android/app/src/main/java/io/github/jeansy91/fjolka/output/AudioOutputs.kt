package io.github.jeansy91.fjolka.output

import android.annotation.SuppressLint
import android.content.Context
import android.media.AudioAttributes
import android.media.AudioDeviceCallback
import android.media.AudioDeviceInfo
import android.media.AudioManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import io.github.jeansy91.fjolka.cast.cleanName
import org.json.JSONArray
import org.json.JSONObject

/** One of the phone's audio outputs, as far as the list needs it. */
data class Output(val type: Int, val productName: String, val active: Boolean)

/** A connected Bluetooth device; `name` is empty if Android has none. */
data class BluetoothOutput(val name: String, val active: Boolean)

private const val MAX_OUTPUTS = 16

// Only numbers: an older Android never reports the ones it doesn't know.
// Not SCO, which is for calls: the same headset would be listed twice.
@SuppressLint("InlinedApi")
private val bluetoothTypes = setOf(
    AudioDeviceInfo.TYPE_BLUETOOTH_A2DP,
    AudioDeviceInfo.TYPE_BLE_HEADSET,
    AudioDeviceInfo.TYPE_BLE_SPEAKER,
    AudioDeviceInfo.TYPE_BLE_BROADCAST,
    AudioDeviceInfo.TYPE_HEARING_AID,
    AudioDeviceInfo.TYPE_BLE_HEARING_AID,
)

/** The Bluetooth ones, each name once: LE devices can appear as two. `model` is the phone's. */
fun bluetoothOutputs(outputs: List<Output>, model: String): List<BluetoothOutput> {
    val byName = LinkedHashMap<String, Boolean>()
    for (output in outputs) {
        if (output.type !in bluetoothTypes) continue
        val name = outputName(output.productName, model)
        byName[name] = byName[name] == true || output.active
    }
    return byName.entries.take(MAX_OUTPUTS).map { BluetoothOutput(it.key, it.value) }
}

// Without a name of the device, Android gives the phone's model instead.
private fun outputName(productName: String, model: String): String {
    val name = cleanName(productName)
    return if (productName == model || name == cleanName(model)) "" else name
}

/** The message `audioOutputs` for the page. */
fun audioOutputsMessage(outputs: List<BluetoothOutput>): JSONObject {
    val bluetooth = JSONArray()
    for (output in outputs) bluetooth.put(JSONObject().put("name", output.name).put("active", output.active))
    return JSONObject().put("type", "audioOutputs").put("bluetooth", bluetooth)
}

/**
 * Tells the page which Bluetooth audio devices the phone is connected to
 * (docs/android.md). Needs no permission. Call on the main thread.
 */
class AudioOutputs(context: Context, private val send: (String) -> Unit) {
    private val audio = context.getSystemService(AudioManager::class.java)
    private val main = Handler(Looper.getMainLooper())
    private var sent: List<BluetoothOutput>? = null
    private var started = false
    private val again = Runnable { refresh() }
    private val callback = object : AudioDeviceCallback() {
        override fun onAudioDevicesAdded(addedDevices: Array<out AudioDeviceInfo>) = changed()
        override fun onAudioDevicesRemoved(removedDevices: Array<out AudioDeviceInfo>) = changed()
    }

    fun start() {
        if (started) return
        started = true
        try {
            audio.registerAudioDeviceCallback(callback, main)
        } catch (_: RuntimeException) {
            // No news of changes then; report and refresh still work.
        }
        // What happened while stopped.
        refresh()
    }

    fun stop() {
        if (!started) return
        started = false
        main.removeCallbacks(again)
        try {
            audio.unregisterAudioDeviceCallback(callback)
        } catch (_: RuntimeException) {
            // The audio service is gone, and the callback with it.
        }
    }

    /** Sends the list, changed or not: the page is new. */
    fun report() {
        post(read() ?: emptyList())
    }

    /** Sends the list if it isn't the one sent last. */
    fun refresh() {
        val outputs = read() ?: return
        if (outputs != sent) post(outputs)
    }

    // The routing can settle a moment after the devices have changed.
    private fun changed() {
        if (!started) return
        refresh()
        main.removeCallbacks(again)
        main.postDelayed(again, SETTLE_MS)
    }

    private fun post(outputs: List<BluetoothOutput>) {
        sent = outputs
        send(audioOutputsMessage(outputs).toString())
    }

    // Null if the audio service failed.
    private fun read(): List<BluetoothOutput>? = try {
        val media = mediaDeviceIds()
        val outputs = audio.getDevices(AudioManager.GET_DEVICES_OUTPUTS).map {
            Output(it.type, it.productName?.toString().orEmpty(), it.id in media)
        }
        bluetoothOutputs(outputs, Build.MODEL)
    } catch (_: RuntimeException) {
        null
    }

    // Where the media sound goes; older Android doesn't say.
    private fun mediaDeviceIds(): Set<Int> {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return emptySet()
        val music = AudioAttributes.Builder()
            .setUsage(AudioAttributes.USAGE_MEDIA)
            .setContentType(AudioAttributes.CONTENT_TYPE_MUSIC)
            .build()
        return audio.getAudioDevicesForAttributes(music).mapTo(HashSet()) { it.id }
    }

    private companion object {
        const val SETTLE_MS = 500L
    }
}
