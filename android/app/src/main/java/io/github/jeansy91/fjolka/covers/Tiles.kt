package io.github.jeansy91.fjolka.covers

import android.annotation.SuppressLint
import android.content.Context
import android.content.res.Configuration
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Rect
import android.graphics.Typeface
import androidx.core.graphics.createBitmap
import androidx.core.graphics.toColorInt
import io.github.jeansy91.fjolka.R
import java.io.File
import java.io.OutputStream
import java.util.Locale

/** The pictures the app draws for the car. */
object Tiles {
    private const val SIZE = 512

    // Background and, with enough contrast on it, what is drawn there.
    private val COLOURS = listOf(
        "#3EDCB1" to "#06231C",
        "#ED7D4B" to "#2B1003",
        "#8A92FF" to "#0F1233",
        "#FFD23F" to "#33260A",
        "#A9CC55" to "#1C2608",
        "#D79AB3" to "#3A1B30",
    ).map { (back, front) -> back.toColorInt() to front.toColorInt() }

    val PALETTES = COLOURS.size

    /** A cover, small enough for a quarter; null if it is no picture. */
    fun read(file: File): Bitmap? {
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeFile(file.path, bounds)
        if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return null
        val options = BitmapFactory.Options()
        options.inSampleSize = Integer.highestOneBit(maxOf(minOf(bounds.outWidth, bounds.outHeight) / (SIZE / 2), 1))
        return BitmapFactory.decodeFile(file.path, options)
    }

    /** Four covers, two by two. */
    fun collage(covers: List<Bitmap>, out: OutputStream) = draw(out, Bitmap.CompressFormat.JPEG) { canvas ->
        val half = SIZE / 2
        covers.take(4).forEachIndexed { i, cover ->
            val left = i % 2 * half
            val top = i / 2 * half
            // The middle of a cover that isn't square.
            val side = minOf(cover.width, cover.height)
            val x = (cover.width - side) / 2
            val y = (cover.height - side) / 2
            canvas.drawBitmap(
                cover, Rect(x, y, x + side, y + side), Rect(left, top, left + half, top + half),
                Paint(Paint.FILTER_BITMAP_FLAG),
            )
        }
    }

    /** "Daily mix" at the top, the mix's number large at the bottom. */
    @SuppressLint("AppBundleLocaleChanges") // An APK holds all languages.
    fun mix(context: Context, palette: Int, position: Int, language: String, out: OutputStream) {
        val localized = Configuration(context.resources.configuration).apply { setLocale(Locale.forLanguageTag(language)) }
        val word = context.createConfigurationContext(localized).getString(R.string.daily_mix_word)
        val (back, front) = COLOURS[palette]
        draw(out, Bitmap.CompressFormat.PNG) { canvas ->
            canvas.drawColor(back)
            val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
                color = front
                typeface = Typeface.DEFAULT_BOLD
                textSize = SIZE / 9f
            }
            canvas.drawText(word, SIZE / 11f, SIZE / 14f - paint.ascent(), paint)
            paint.textSize = SIZE * 0.62f
            canvas.drawText(position.toString(), SIZE / 11f, SIZE - SIZE / 11f, paint)
        }
    }

    /** The theme's icon on a colour; without a known one, the playlist sign. */
    fun theme(context: Context, palette: Int, icon: String?, out: OutputStream) {
        val (back, front) = COLOURS[palette]
        val side = (SIZE * 0.46f).toInt()
        val start = (SIZE - side) / 2
        val path = icon?.let(ThemeIcons::path)
        draw(out, Bitmap.CompressFormat.PNG) { canvas ->
            canvas.drawColor(back)
            if (path != null) {
                val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
                    color = front
                    style = Paint.Style.STROKE
                    strokeWidth = 2f
                    strokeCap = Paint.Cap.ROUND
                    strokeJoin = Paint.Join.ROUND
                }
                // Path and line width are on the icon's 24px grid.
                canvas.translate(start.toFloat(), start.toFloat())
                canvas.scale(side / 24f, side / 24f)
                canvas.drawPath(path, paint)
            } else {
                val sign = requireNotNull(context.getDrawable(R.drawable.ic_tab_playlists)).mutate()
                sign.setTint(front)
                sign.setBounds(start, start, start + side, start + side)
                sign.draw(canvas)
            }
        }
    }

    private inline fun draw(out: OutputStream, format: Bitmap.CompressFormat, paint: (Canvas) -> Unit) {
        val bitmap = createBitmap(SIZE, SIZE)
        paint(Canvas(bitmap))
        bitmap.compress(format, 90, out)
        bitmap.recycle()
    }
}
