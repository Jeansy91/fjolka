@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka.player

import android.content.Context
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.exoplayer.upstream.DefaultLoadErrorHandlingPolicy
import androidx.media3.exoplayer.upstream.LoadErrorHandlingPolicy
import io.github.jeansy91.fjolka.net.ServerHttp

/** The ExoPlayer as the app uses it. */
object PlayerFactory {
    private const val BUFFER_MS = 5 * 60_000

    // Held in memory: about six minutes of FLAC in CD quality, 20 of Opus at 320 kbit/s.
    private const val BUFFER_BYTES = 48 * 1024 * 1024

    fun create(context: Context, http: ServerHttp): ExoPlayer =
        configure(ExoPlayer.Builder(context), http).build().also {
            it.setAudioAttributes(
                AudioAttributes.Builder().setUsage(C.USAGE_MEDIA).setContentType(C.AUDIO_CONTENT_TYPE_MUSIC).build(),
                true,
            )
            it.setHandleAudioBecomingNoisy(true)
            it.setWakeMode(C.WAKE_MODE_NETWORK)
        }

    private fun configure(builder: ExoPlayer.Builder, http: ServerHttp): ExoPlayer.Builder =
        builder.setMediaSourceFactory(mediaSources(http)).setLoadControl(farAhead())

    /**
     * Loads far ahead, the next songs included, so that a dead zone on the road
     * isn't heard. Minimum and maximum are the same on purpose: loading goes on
     * in small steps. Longer pauses could make a proxy close a live transcode.
     */
    fun farAhead(): DefaultLoadControl = DefaultLoadControl.Builder()
        .setBufferDurationsMs(
            BUFFER_MS,
            BUFFER_MS,
            DefaultLoadControl.DEFAULT_BUFFER_FOR_PLAYBACK_MS,
            DefaultLoadControl.DEFAULT_BUFFER_FOR_PLAYBACK_AFTER_REBUFFER_MS,
        )
        .setTargetBufferBytes(BUFFER_BYTES)
        .build()

    fun mediaSources(http: ServerHttp): DefaultMediaSourceFactory =
        DefaultMediaSourceFactory(OriginDataSource.Factory(http)).setLoadErrorHandlingPolicy(NoRestartPolicy())

    /**
     * A live transcode can't be continued where it broke off: ExoPlayer's retry
     * would start the song over. Report the error instead; the controller
     * resumes with `start=`.
     */
    private class NoRestartPolicy : DefaultLoadErrorHandlingPolicy() {
        override fun getRetryDelayMsFor(info: LoadErrorHandlingPolicy.LoadErrorInfo): Long {
            val live = info.loadEventInfo.dataSpec.uri.getQueryParameter("format") != null
            return if (live && info.loadEventInfo.bytesLoaded > 0) C.TIME_UNSET else super.getRetryDelayMsFor(info)
        }
    }
}
