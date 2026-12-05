package io.github.taosama.collie.notification

import android.app.Notification
import android.app.PendingIntent
import android.content.Context
import android.text.TextPaint
import android.text.TextUtils
import android.util.TypedValue
import android.view.View
import android.widget.RemoteViews
import androidx.core.content.ContextCompat
import io.github.taosama.collie.R
import io.github.taosama.collie.ui.Routes
import java.util.Locale

/**
 * Builds the polished per-decision card ([R.layout.notification_decision]): brand tile, crisp
 * headline, cleaned summary and up to three pill buttons whose labels are shortened for the
 * notification slots while the full option text stays in each button's PendingIntent extra.
 *
 * The card is posted on [REMINDER_CHANNEL] under the stable `collie-pending/<digest>` tag; the
 * standard public version keeps the lock-screen copy generic.
 */
internal object DecisionNotificationViews {
    private val buttonIds = intArrayOf(
        R.id.dc_button_0,
        R.id.dc_button_1,
        R.id.dc_button_2,
    )

    fun build(
        context: Context,
        notice: Notice,
        scope: String,
        timeoutMillis: Long?,
        deleteIntent: PendingIntent,
    ): Notification {
        val views = RemoteViews(context.packageName, R.layout.notification_decision)
        views.setTextViewText(R.id.dc_headline, notice.title)
        val summary = cleanDecisionSummary(notice.summary)
        views.setTextViewText(R.id.dc_summary, summary)

        val contentIntent = Routes.pendingIntent(context, notice.route, scope)
        views.setOnClickPendingIntent(R.id.dc_card, contentIntent)
        bindButtons(context, views, notice, scope)

        val publicCopy = notice.publicCopy(stale = false)
        val publicVersion = Notification.Builder(context, REMINDER_CHANNEL)
            .setSmallIcon(R.drawable.ic_collie_notification)
            .setContentTitle(publicCopy.title.resolve(context))
            .setContentText(publicCopy.body.resolve(context))
            .build()

        val builder = Notification.Builder(context, REMINDER_CHANNEL)
            .setSmallIcon(R.drawable.ic_collie_notification)
            .setContentTitle(notice.title)
            .setContentText(summary)
            .setCustomContentView(views)
            .setCustomBigContentView(views)
            .setContentIntent(contentIntent)
            .setDeleteIntent(deleteIntent)
            .setVisibility(Notification.VISIBILITY_PRIVATE)
            .setPublicVersion(publicVersion)
            .setOnlyAlertOnce(true)
            .setWhen((notice.updatedAt ?: notice.fetchedAt).toEpochMilli())
            .setCategory(Notification.CATEGORY_REMINDER)
            .setLocalOnly(true)
            .setAllowSystemGeneratedContextualActions(false)
        timeoutMillis?.let(builder::setTimeoutAfter)
        return builder.build()
    }

    private fun bindButtons(
        context: Context,
        views: RemoteViews,
        notice: Notice,
        scope: String,
    ) {
        val actions = notice.pending?.notificationActions().orEmpty()
        val labels = distinctChoiceLabels(
            actions.map { it.choice },
            context.getString(R.string.decision_acknowledged),
        )
        if (actions.isEmpty() || labels == null || !visibleButtonLabelsFitDistinctly(context, labels)) {
            views.setViewVisibility(R.id.dc_buttons, View.GONE)
            return
        }
        views.setViewVisibility(R.id.dc_buttons, View.VISIBLE)
        buttonIds.forEachIndexed { index, viewId ->
            val action = actions.getOrNull(index)
            if (action == null) {
                views.setViewVisibility(viewId, View.GONE)
                return@forEachIndexed
            }
            views.setViewVisibility(viewId, View.VISIBLE)
            views.setTextViewText(viewId, labels[index])
            views.setOnClickPendingIntent(viewId, decisionActionPendingIntent(context, scope, action))
            if (index == 0) {
                views.setInt(viewId, "setBackgroundResource", R.drawable.bg_nc_primary_button)
                views.setTextColor(
                    viewId,
                    ContextCompat.getColor(context, R.color.nc_button_primary_text),
                )
            } else {
                views.setInt(viewId, "setBackgroundResource", R.drawable.bg_nc_dark_secondary_button)
                views.setTextColor(
                    viewId,
                    ContextCompat.getColor(context, R.color.nc_dark_fg),
                )
            }
        }
    }

    /**
     * Checks that equal-width single-line buttons on `notification_decision.xml` do not ellipsize
     * two different options into the same visible string at the current screen width and font scale.
     * Combines real [TextUtils.ellipsize] measurement with a conservative wide-glyph em-width floor
     * so CJK/emoji widths are never underestimated when a fallback font lacks metrics.
     */
    internal fun visibleButtonLabelsFitDistinctly(context: Context, labels: List<String>): Boolean {
        if (labels.size <= 1) return true
        val metrics = context.resources.displayMetrics
        val cardWidthDp = minOf(metrics.widthPixels / metrics.density, 360f) - 16f
        val contentWidthDp = (cardWidthDp - 32f).coerceAtLeast(0f)
        val gapsDp = 8f * (labels.size - 1)
        val buttonTextWidthDp = ((contentWidthDp - gapsDp) / labels.size) - 12f
        if (buttonTextWidthDp <= 0f) return false
        val availablePx = buttonTextWidthDp * metrics.density
        val fontScale = maxOf(context.resources.configuration.fontScale, 1f)
        val textSizePx = maxOf(
            TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_SP, 13f, metrics),
            13f * metrics.density * fontScale,
        )
        val paint = TextPaint().apply { textSize = textSizePx }

        val paintRendered = labels.map { label ->
            TextUtils.ellipsize(label, paint, availablePx, TextUtils.TruncateAt.END)
                .toString()
                .lowercase(Locale.ROOT)
        }
        if (paintRendered.distinct().size != paintRendered.size) return false

        val floorRendered = labels.map { label ->
            ellipsizeWithFloor(label, paint, textSizePx, availablePx).lowercase(Locale.ROOT)
        }
        return floorRendered.distinct().size == floorRendered.size
    }

    private fun ellipsizeWithFloor(
        label: String,
        paint: TextPaint,
        textSizePx: Float,
        availablePx: Float,
    ): String {
        val codePoints = label.codePoints().toArray()
        val widths = FloatArray(codePoints.size) { index ->
            val glyph = String(codePoints, index, 1)
            val floor = if (codePoints[index] <= 0x7F) textSizePx * 0.55f else textSizePx
            maxOf(paint.measureText(glyph), floor)
        }
        if (widths.sum() <= availablePx) return label
        val ellipsisWidth = maxOf(paint.measureText("…"), textSizePx * 0.8f)
        val budget = availablePx - ellipsisWidth
        if (budget <= 0f) return "…"
        var used = 0f
        var count = 0
        while (count < widths.size && used + widths[count] <= budget) {
            used += widths[count]
            count++
        }
        return String(codePoints, 0, count) + "…"
    }
}
