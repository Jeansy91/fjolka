@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka.player

import android.content.Context
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.exoplayer.upstream.DefaultLoadErrorHandlingPolicy
import androidx.media3.exoplayer.upstream.LoadErrorHandlingPolicy
import io.github.jeansy91.fjolka.net.ServerHttp

/** The ExoPlayer as the app uses it. */
object PlayerFactory {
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
        builder.setMediaSourceFactory(mediaSources(http))

    fun mediaSources(http: ServerHttp): DefaultMediaSourceFactory =
        DefaultMediaSourceFactory(LocalOrOriginDataSource.Factory(OriginDataSource.Factory(http))).setLoadErrorHandlingPolicy(NoRestartPolicy())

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
