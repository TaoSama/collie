package io.github.taosama.collie.notification

import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Path
import android.graphics.drawable.Icon
import android.util.DisplayMetrics
import androidx.core.graphics.createBitmap

internal object LiveNoticeIcons {
    private const val ICON_DP = 24
    private const val SCALE = 4
    private const val TRACK_ALPHA = 112
    private const val TOP = -90f
    private const val FULL_CIRCLE = 360f

    fun attention(): Icon = render { paint ->
        drawCircle(12f, 12f, 8.5f, paint)
        drawLine(12f, 7.5f, 12f, 12.5f, paint)
        paint.style = Paint.Style.FILL
        drawCircle(12f, 16f, 1.15f, paint)
    }

    fun progress(completed: Int, total: Int): Icon {
        require(total > 0)
        val fraction = completed.coerceIn(0, total) / total.toFloat()
        return render { paint ->
            paint.alpha = TRACK_ALPHA
            drawCircle(12f, 12f, 8f, paint)
            paint.alpha = 255
            paint.strokeWidth = 3.4f
            drawArc(4f, 4f, 20f, 20f, TOP, FULL_CIRCLE * fraction, false, paint)
        }
    }

    fun longTask(): Icon = render { paint ->
        paint.strokeWidth = 3f
        drawArc(4f, 4f, 20f, 20f, -78f, 125f, false, paint)
        drawArc(4f, 4f, 20f, 20f, 102f, 125f, false, paint)
    }

    fun running(): Icon = render { paint ->
        paint.strokeWidth = 2.6f
        drawPath(Path().apply {
            moveTo(3f, 12f)
            lineTo(7f, 12f)
            lineTo(10f, 6f)
            lineTo(14f, 18f)
            lineTo(17f, 12f)
            lineTo(21f, 12f)
        }, paint)
    }

    fun stale(): Icon = render { paint ->
        drawArc(4f, 4f, 20f, 20f, -38f, 292f, false, paint)
        drawPath(Path().apply {
            moveTo(5f, 4f)
            lineTo(9.8f, 4.3f)
            lineTo(8.3f, 8.8f)
        }, paint)
    }

    private fun render(draw: Canvas.(Paint) -> Unit): Icon {
        val bitmap = createBitmap(ICON_DP * SCALE, ICON_DP * SCALE)
        bitmap.density = DisplayMetrics.DENSITY_XXXHIGH
        // System surfaces tint this alpha mask. Keep every stroke white.
        val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            color = Color.WHITE
            style = Paint.Style.STROKE
            strokeWidth = 2.2f
            strokeCap = Paint.Cap.ROUND
            strokeJoin = Paint.Join.ROUND
        }
        val canvas = Canvas(bitmap)
        canvas.scale(SCALE.toFloat(), SCALE.toFloat())
        canvas.draw(paint)
        return Icon.createWithBitmap(bitmap)
    }
}
