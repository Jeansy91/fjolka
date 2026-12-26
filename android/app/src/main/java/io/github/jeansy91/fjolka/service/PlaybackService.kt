@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka.service

import android.annotation.SuppressLint
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.os.Handler
import android.os.Looper
import android.util.Log
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import androidx.media3.common.Player
import androidx.media3.session.CommandButton
import androidx.media3.session.DefaultMediaNotificationProvider
import androidx.media3.session.MediaLibraryService
import androidx.media3.session.MediaSession
import androidx.media3.session.MediaStyleNotificationHelper
import androidx.media3.session.SessionCommand
import com.google.common.util.concurrent.Futures
import com.google.common.util.concurrent.ListenableFuture
import io.github.jeansy91.fjolka.Fjolka
import io.github.jeansy91.fjolka.R
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.player.PlayerController
import io.github.jeansy91.fjolka.player.Radio
import io.github.jeansy91.fjolka.player.SessionPlayer
import io.github.jeansy91.fjolka.ui.MainActivity

/**
 * Keeps playback alive in the foreground and offers it to the system and to
 * Android Auto. Media3 moves it to the foreground while the player plays, and
 * on a swipe from the recent apps stops it only if nothing plays.
 */
class PlaybackService : MediaLibraryService() {
    private var session: MediaLibrarySession? = null

    private var carWatcher: BroadcastReceiver? = null
    // The context and radio the queue's title is for.
    private var titled: Pair<String, Radio?>? = null

    // In the foreground for a play that Media3 hasn't seen yet.
    private var starting = false
    private val whenRefused = object : Player.Listener {
        // Focus refused, the song failed or paused right away: let Media3 decide again.
        override fun onPlayWhenReadyChanged(playWhenReady: Boolean, reason: Int) {
            if (playWhenReady || !starting) return
            starting = false
            Handler(Looper.getMainLooper()).post { if (session != null) triggerNotificationUpdate() }
        }
    }

    override fun onCreate() {
        super.onCreate()
        val controller = Fjolka.controller(this)
        // Also plans the daily look for a new version, when only the car runs the app.
        Fjolka.updater(this)
        val prefs = Prefs(this)
        val tree = BrowseTree(this, Fjolka.carApi(this)) { prefs.range }
        val open = PendingIntent.getActivity(
            this, 0, Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        setMediaNotificationProvider(
            DefaultMediaNotificationProvider.Builder(this).build().apply { setSmallIcon(R.drawable.ic_notification) },
        )
        val autoplay = Fjolka.carAutoplay(this)
        val callback = LibraryCallback(this, tree, controller, autoplay::connected) { loading ->
            if (loading) enterForeground() else leaveForeground()
        }
        val player = SessionPlayer(controller)
        val created = MediaLibrarySession.Builder(this, player, callback)
            .setSessionActivity(open)
            .setMediaButtonPreferences(buttons(Shown()))
            .build()
        session = created
        var shown = Shown()
        var car = inCar()
        val show = {
            val track = controller.current?.track
            val now = Shown(track?.liked == true, track?.disliked == true, controller.shuffled, controller.canShuffle, car)
            if (now != shown) {
                shown = now
                created.setMediaButtonPreferences(buttons(now))
            }
        }
        controller.onCurrentChanged = {
            show()
            title(tree, controller, player)
        }
        controller.onCurrentChanged?.invoke()
        carWatcher = CarEnvironment.watch(this) {
            car = inCar()
            show()
        }
        controller.beforePlay = ::enterForeground
        controller.player.addListener(whenRefused)
        Fjolka.autoAttached = { created.connectedControllers.any(created::isAutoCompanionController) }
    }

    private fun inCar(): Boolean = packageManager.hasSystemFeature(PackageManager.FEATURE_AUTOMOTIVE) ||
        Fjolka.carConnection(this).let { it != null && it != 0 }

    // Looked up whenever something else plays, also when the phone started it.
    private fun title(tree: BrowseTree, controller: PlayerController, player: SessionPlayer) {
        val of = controller.context to controller.radio
        if (of == titled) return
        titled = of
        player.queueTitle = null
        Fjolka.io.execute {
            val name = try {
                tree.name(of.first, of.second)
            } catch (e: Exception) {
                // Only a title: never in the way of the music.
                Log.w(CarAutoplay.TAG, "could not name the queue", e)
                null
            }
            Handler(Looper.getMainLooper()).post {
                // Something else may play by now, or the service be gone.
                if (session != null && titled == of) player.queueTitle = name
            }
        }
    }

    /**
     * Android 15 gives audio focus to a background app only if it runs a
     * foreground service already, and Media3 starts one only once the player
     * plays: too late for the car, a headset button or a notification. So start
     * it here, with the notification Media3 then takes over (same ID).
     */
    @SuppressLint("InlinedApi") // ServiceCompat drops the type where there is none.
    private fun enterForeground() {
        val open = session ?: return
        val id = DefaultMediaNotificationProvider.DEFAULT_NOTIFICATION_ID
        val shown = getSystemService(NotificationManager::class.java).activeNotifications.firstOrNull { it.id == id }
        try {
            ContextCompat.startForegroundService(this, Intent(this, PlaybackService::class.java))
            ServiceCompat.startForeground(
                this, id, shown?.notification ?: placeholder(open), ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK,
            )
            starting = true
        } catch (e: IllegalStateException) {
            // ForegroundServiceStartNotAllowedException: try to play all the same.
            Log.w(CarAutoplay.TAG, "could not enter the foreground", e)
        }
    }

    // What was to be played didn't come: let Media3 decide about the foreground.
    private fun leaveForeground() {
        if (!starting) return
        starting = false
        if (session != null) triggerNotificationUpdate()
    }

    private fun placeholder(open: MediaLibrarySession): Notification {
        val channel = DefaultMediaNotificationProvider.DEFAULT_CHANNEL_ID
        getSystemService(NotificationManager::class.java).createNotificationChannel(
            NotificationChannel(
                channel, getString(DefaultMediaNotificationProvider.DEFAULT_CHANNEL_NAME_RESOURCE_ID),
                NotificationManager.IMPORTANCE_LOW,
            ),
        )
        val track = Fjolka.controller(this).current?.track
        return NotificationCompat.Builder(this, channel)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(track?.title)
            .setContentText(track?.artist)
            .setContentIntent(open.sessionActivity)
            .setStyle(MediaStyleNotificationHelper.MediaStyle(open))
            .setOnlyAlertOnce(true)
            .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
            .build()
    }

    // Until Media3 has seen the play it would take the service out of the foreground again.
    override fun onUpdateNotificationAsync(
        session: MediaSession,
        startInForegroundRequired: Boolean,
    ): ListenableFuture<Void?> {
        if (starting) {
            if (!startInForegroundRequired) return Futures.immediateVoidFuture()
            starting = false
        }
        return super.onUpdateNotificationAsync(session, startInForegroundRequired)
    }

    // What the buttons show.
    private data class Shown(
        val liked: Boolean = false,
        val disliked: Boolean = false,
        val shuffled: Boolean = false,
        val canShuffle: Boolean = false,
        val car: Boolean = false,
    )

    // The order counts: all are "overflow" buttons, so the car and the system's
    // media controls place them in this order, as many as they have room for.
    // Both read the same session: the car shows dislike last, the phone (Android 13
    // and later has room for two) keeps it next to like.
    private fun buttons(shown: Shown): List<CommandButton> {
        val like = button(
            if (shown.liked) CommandButton.ICON_HEART_FILLED else CommandButton.ICON_HEART_UNFILLED,
            LibraryCallback.LIKE, if (shown.liked) R.string.unlike else R.string.like,
        )
        val dislike = button(
            if (shown.disliked) CommandButton.ICON_THUMB_DOWN_FILLED else CommandButton.ICON_THUMB_DOWN_UNFILLED,
            LibraryCallback.DISLIKE, if (shown.disliked) R.string.undislike else R.string.dislike,
        )
        val others = listOfNotNull(
            button(
                if (shown.shuffled) CommandButton.ICON_SHUFFLE_ON else CommandButton.ICON_SHUFFLE_OFF,
                LibraryCallback.SHUFFLE, if (shown.shuffled) R.string.shuffle_off else R.string.shuffle,
            ).takeIf { shown.canShuffle },
            button(CommandButton.ICON_RADIO, LibraryCallback.RADIO, R.string.start_radio),
        )
        return if (shown.car) listOf(like) + others + dislike else listOf(like, dislike) + others
    }

    private fun button(icon: Int, command: SessionCommand, name: Int): CommandButton =
        CommandButton.Builder(icon).setSessionCommand(command).setDisplayName(getString(name)).build()

    override fun onGetSession(controllerInfo: MediaSession.ControllerInfo): MediaLibrarySession? = session

    override fun onDestroy() {
        val controller = Fjolka.controller(this)
        controller.closing()
        controller.onCurrentChanged = null
        controller.beforePlay = null
        carWatcher?.let(::unregisterReceiver)
        carWatcher = null
        titled = null
        Fjolka.autoAttached = { false }
        controller.player.removeListener(whenRefused)
        starting = false
        session?.run {
            player.release()
            release()
        }
        session = null
        super.onDestroy()
    }
}
