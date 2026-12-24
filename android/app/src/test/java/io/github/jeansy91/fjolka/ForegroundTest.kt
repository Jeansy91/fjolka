@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka

import android.content.Context
import android.media.AudioManager
import android.os.Bundle
import android.os.Looper
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.Player
import androidx.media3.session.DefaultMediaNotificationProvider
import androidx.media3.session.MediaBrowser
import androidx.media3.session.MediaSession
import io.github.jeansy91.fjolka.service.PlaybackService
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.android.controller.ServiceController
import java.util.concurrent.TimeUnit

/** A play without the app on screen: foreground first, then audio focus (Android 15). */
@RunWith(RobolectricTestRunner::class)
class ForegroundTest {
    @get:Rule
    val app = Harness()

    private lateinit var service: ServiceController<PlaybackService>
    private lateinit var browser: MediaBrowser
    // The foreground notification's ID at each moment the player was told to play.
    private val foregroundAtPlay = mutableListOf<Int>()

    @Before
    fun connect() {
        service = Robolectric.buildService(PlaybackService::class.java).create()
        val caller = MediaSession.ControllerInfo.createTestOnlyControllerInfo(app.context.packageName, 0, 0, 0, 0, true, Bundle.EMPTY, false)
        val session = service.get().onGetSession(caller)!!
        // What binding does: from here on Media3 looks after the notification.
        service.get().addSession(session)
        val future = MediaBrowser.Builder(app.context, session.token).buildAsync()
        app.await("the browser") { future.isDone }
        browser = future.get()
        app.hello()
        app.queue(listOf(1, 2))
        app.controller.player.addListener(object : Player.Listener {
            override fun onPlayWhenReadyChanged(playWhenReady: Boolean, reason: Int) {
                if (playWhenReady) foregroundAtPlay.add(shadowOf(service.get()).lastForegroundNotificationId)
            }
        })
        app.await { browser.mediaItemCount == 2 }
    }

    @After
    fun disconnect() {
        browser.release()
        app.idle()
        service.destroy()
        app.idle()
    }

    @Test
    fun theServiceIsInTheForegroundBeforeThePlayerPlays() {
        browser.prepare()
        browser.play()
        app.await("the play") { foregroundAtPlay.isNotEmpty() }
        assertEquals(DefaultMediaNotificationProvider.DEFAULT_NOTIFICATION_ID, foregroundAtPlay.first())
    }

    @Test
    fun aRefusedFocusDoesNotKeepTheServiceInTheForeground() {
        val attributes = AudioAttributes.Builder().setUsage(C.USAGE_MEDIA).build()
        app.controller.player.setAudioAttributes(attributes, true)
        val audio = app.context.getSystemService(Context.AUDIO_SERVICE) as AudioManager
        shadowOf(audio).setNextFocusRequestResponse(AudioManager.AUDIOFOCUS_REQUEST_FAILED)
        browser.prepare()
        browser.play()
        app.await("the refusal") { foregroundAtPlay.isNotEmpty() && !app.controller.player.playWhenReady }
        // Past Media3's own grace period after a pause.
        shadowOf(Looper.getMainLooper()).idleFor(11, TimeUnit.MINUTES)
        app.await("the background") { shadowOf(service.get()).isForegroundStopped }
    }
}
