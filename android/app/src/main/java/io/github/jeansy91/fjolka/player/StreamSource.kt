package io.github.jeansy91.fjolka.player

import io.github.jeansy91.fjolka.data.Track
import java.util.Locale

data class StreamUrl(val url: String, val transcoded: Boolean)

/** Which URL a song is streamed from; the native twin of web/src/lib/stream.svelte.ts. */
object StreamSource {
    private val playable = setOf("mp3", "flac", "m4a", "mp4", "aac", "ogg", "oga", "opus", "wav")

    // kbit/s of Opus per quality, the same as the web app's.
    private val opusBitrates = mapOf("max" to 320, "high" to 192, "normal" to 128, "low" to 64)

    fun playable(format: String): Boolean = format in playable

    /**
     * The original if that is what the listener wants and ExoPlayer plays the
     * format, otherwise an Opus transcode (every supported Android decodes it).
     * `force` asks for a transcode after the original failed.
     */
    fun of(
        origin: String,
        track: Track,
        quality: String,
        transcode: Boolean,
        force: Boolean = false,
        startMs: Long = 0,
    ): StreamUrl {
        val base = "$origin/api/tracks/${track.id}/stream"
        val original = quality == "original" && track.format in playable && !force
        if (original || !transcode) return StreamUrl(base, false)
        val bitrate = opusBitrates[quality] ?: opusBitrates.getValue("max")
        var url = "$base?format=opus&bitrate=$bitrate"
        if (startMs > 0) url += "&start=" + String.format(Locale.ROOT, "%.1f", startMs / 1000.0)
        return StreamUrl(url, true)
    }
}
