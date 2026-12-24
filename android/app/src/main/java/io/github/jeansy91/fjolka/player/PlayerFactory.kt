@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka.player

import android.app.ActivityManager
import android.content.Context
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.exoplayer.upstream.DefaultLoadErrorHandlingPolicy
import androidx.media3.exoplayer.upstream.LoadErrorHandlingPolicy
import io.github.jeansy91.fjolka.Fjolka
import io.github.jeansy91.fjolka.cache.CachingDataSource
import io.github.jeansy91.fjolka.cache.SongCache
import io.github.jeansy91.fjolka.net.ServerHttp

/** The ExoPlayer as the app uses it. */
object PlayerFactory {
    private const val BUFFER_MS = 15 * 60_000

    // Held in memory. In CD quality FLAC 96 MB are about 13 minutes.
    private const val MAX_BUFFER_MB = 96

    fun create(context: Context, http: ServerHttp): ExoPlayer =
        configure(ExoPlayer.Builder(context), context, http).build().also {
            it.setAudioAttributes(
                AudioAttributes.Builder().setUsage(C.USAGE_MEDIA).setContentType(C.AUDIO_CONTENT_TYPE_MUSIC).build(),
                true,
            )
            it.setHandleAudioBecomingNoisy(true)
            it.setWakeMode(C.WAKE_MODE_NETWORK)
        }

    private fun configure(builder: ExoPlayer.Builder, context: Context, http: ServerHttp): ExoPlayer.Builder =
        builder.setMediaSourceFactory(mediaSources(http, Fjolka.songCache(context))).setLoadControl(farAhead(context))

    /**
     * Loads far ahead, about the next three songs, so that neither a dead zone on
     * the road nor a skip is heard. It takes at most a third of the memory the
     * phone gives the app. Minimum and maximum are the same on purpose: loading goes on
     * in small steps. Longer pauses could make a proxy close a live transcode.
     */
    fun farAhead(context: Context): DefaultLoadControl = DefaultLoadControl.Builder()
        .setBufferDurationsMs(
            BUFFER_MS,
            BUFFER_MS,
            DefaultLoadControl.DEFAULT_BUFFER_FOR_PLAYBACK_MS,
            DefaultLoadControl.DEFAULT_BUFFER_FOR_PLAYBACK_AFTER_REBUFFER_MS,
        )
        .setTargetBufferBytes(bufferBytes(context))
        .build()

    private fun bufferBytes(context: Context): Int {
        val memoryMb = context.getSystemService(ActivityManager::class.java).memoryClass
        return minOf(MAX_BUFFER_MB, memoryMb / 3) * 1024 * 1024
    }

    fun mediaSources(http: ServerHttp, cache: SongCache): DefaultMediaSourceFactory {
        val remote = CachingDataSource.Factory(OriginDataSource.Factory(http), cache)
        return DefaultMediaSourceFactory(LocalOrOriginDataSource.Factory(remote)).setLoadErrorHandlingPolicy(NoRestartPolicy())
    }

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
