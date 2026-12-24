package io.github.jeansy91.fjolka.service

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.media.AudioManager
import android.util.Log
import androidx.core.content.ContextCompat
import androidx.core.net.toUri

/** The phone's side of [CarAutoplay]. */
object CarEnvironment {
    // What androidx.car.app.connection.CarConnection reads; the library isn't worth it for this.
    private val CONNECTION = "content://androidx.car.app.connection".toUri()
    private const val COLUMN = "CarConnectionState"
    private const val CHANGED = "androidx.car.app.connection.action.CAR_CONNECTION_UPDATED"

    /** 0 none, 1 Automotive OS, 2 Android Auto; null if nobody answers. */
    fun connection(context: Context): Int? = try {
        context.contentResolver.query(CONNECTION, arrayOf(COLUMN), null, null, null)?.use {
            val column = it.getColumnIndex(COLUMN)
            if (column >= 0 && it.moveToNext()) it.getInt(column) else null
        }
    } catch (e: Exception) {
        Log.w(CarAutoplay.TAG, "could not read the car connection", e)
        null
    }

    fun otherAudio(context: Context): Boolean {
        val audio = context.getSystemService(AudioManager::class.java) ?: return false
        // A call counts too.
        return audio.isMusicActive || audio.mode != AudioManager.MODE_NORMAL
    }

    fun watch(context: Context, changed: () -> Unit): BroadcastReceiver {
        val receiver = object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent) = changed()
        }
        // Exported: Android Auto sends it.
        ContextCompat.registerReceiver(context, receiver, IntentFilter(CHANGED), ContextCompat.RECEIVER_EXPORTED)
        return receiver
    }
}
