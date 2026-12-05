package io.github.taosama.collie.notification

import android.app.Notification
import android.app.PendingIntent
import android.content.Context
import android.view.View
import android.widget.RemoteViews
import androidx.core.content.ContextCompat
import io.github.taosama.collie.R
import io.github.taosama.collie.ui.Routes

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
        if (actions.isEmpty() || labels == null) {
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
}
