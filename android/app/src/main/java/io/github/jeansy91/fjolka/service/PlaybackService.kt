@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka.service

import android.app.PendingIntent
import android.content.Intent
import androidx.media3.session.CommandButton
import androidx.media3.session.DefaultMediaNotificationProvider
import androidx.media3.session.MediaLibraryService
import androidx.media3.session.MediaSession
import io.github.jeansy91.fjolka.Fjolka
import io.github.jeansy91.fjolka.R
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.ui.MainActivity

/**
 * Keeps playback alive in the foreground and offers it to the system and to
 * Android Auto. Media3 moves it to the foreground while the player plays, and
 * on a swipe from the recent apps stops it only if nothing plays.
 */
class PlaybackService : MediaLibraryService() {
    private var session: MediaLibrarySession? = null

    override fun onCreate() {
        super.onCreate()
        val controller = Fjolka.controller(this)
        val prefs = Prefs(this)
        val tree = BrowseTree(this, Fjolka.api(this)) { prefs.range }
        val open = PendingIntent.getActivity(
            this, 0, Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        setMediaNotificationProvider(
            DefaultMediaNotificationProvider.Builder(this).build().apply { setSmallIcon(R.drawable.ic_notification) },
        )
        val created = MediaLibrarySession.Builder(
            this, io.github.jeansy91.fjolka.player.SessionPlayer(controller), LibraryCallback(this, tree, controller),
        )
            .setSessionActivity(open)
            .setMediaButtonPreferences(buttons(liked = false))
            .build()
        session = created
        var liked = false
        controller.onCurrentChanged = {
            val now = controller.current?.track?.liked == true
            if (now != liked) {
                liked = now
                created.setMediaButtonPreferences(buttons(now))
            }
        }
        controller.onCurrentChanged?.invoke()
    }

    private fun buttons(liked: Boolean): List<CommandButton> = listOf(
        CommandButton.Builder(if (liked) CommandButton.ICON_HEART_FILLED else CommandButton.ICON_HEART_UNFILLED)
            .setSessionCommand(LibraryCallback.LIKE)
            .setDisplayName(getString(if (liked) R.string.unlike else R.string.like))
            .build(),
        CommandButton.Builder(CommandButton.ICON_RADIO)
            .setSessionCommand(LibraryCallback.RADIO)
            .setDisplayName(getString(R.string.start_radio))
            .build(),
    )

    override fun onGetSession(controllerInfo: MediaSession.ControllerInfo): MediaLibrarySession? = session

    override fun onDestroy() {
        val controller = Fjolka.controller(this)
        controller.closing()
        controller.onCurrentChanged = null
        session?.run {
            player.release()
            release()
        }
        session = null
        super.onDestroy()
    }
}
