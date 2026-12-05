package io.github.taosama.collie.notification

import android.app.Notification
import android.app.PendingIntent
import android.content.Context
import android.graphics.drawable.Icon
import io.github.taosama.collie.R
import io.github.taosama.collie.ui.Routes

/**
 * Pure native [Notification.BigTextStyle] builder for independent reminders on [REMINDER_CHANNEL]
 * (`IMPORTANCE_DEFAULT`), replacing the custom `notification_decision.xml` dark card.
 *
 * - Decision notices expose up to three `distinctChoiceLabels` native actions with
 *   `setAuthenticationRequired(true)`, identical to the island card.
 * - Session reply (`activeBlocked`) and vivo 10s-window anomaly fallback notices carry zero
 *   execution buttons; tapping the card routes straight to `#/d/pane/<id>` or the task route.
 * - Obeys `#t23425`: omits `setLargeIcon` on Xiaomi so HyperOS displays the fixed App icon;
 *   attaches `setLargeIcon(ic_collie)` on vivo / other ROMs.
 */
internal object DecisionNotificationViews {
    fun build(
        context: Context,
        notice: Notice,
        scope: String,
        timeoutMillis: Long?,
        deleteIntent: PendingIntent,
        useLargeBrandIcon: Boolean = false,
    ): Notification {
        val visible = notice.visibleCopy(stale = false)
        val title = visible.title.resolve(context)
        val summary = if (notice.kind == NoticeKind.Decision) {
            cleanDecisionSummary(notice.summary).ifBlank { visible.body.resolve(context) }
        } else {
            visible.body.resolve(context)
        }
        val summaryTag = context.getString(
            when (notice.kind) {
                NoticeKind.Decision -> R.string.live_summary_pending
                NoticeKind.Session -> R.string.live_summary_reply
                NoticeKind.Anomaly -> R.string.live_summary_anomaly
                else -> R.string.live_summary_running
            },
        )
        val contentIntent = Routes.pendingIntent(context, notice.route, scope)
        val smallIcon = Icon.createWithResource(context, R.drawable.ic_collie_notification)

        val publicCopy = notice.copy(count = 1).publicCopy(stale = false)
        val publicVersion = Notification.Builder(context, REMINDER_CHANNEL)
            .setSmallIcon(smallIcon)
            .setContentTitle(publicCopy.title.resolve(context))
            .setContentText(publicCopy.body.resolve(context))
            .setVisibility(Notification.VISIBILITY_PUBLIC)
            .setLocalOnly(true)
            .build()

        val builder = Notification.Builder(context, REMINDER_CHANNEL)
            .setSmallIcon(smallIcon)
            .setContentTitle(title)
            .setContentText(summary)
            .setStyle(
                Notification.BigTextStyle()
                    .bigText(summary)
                    .setSummaryText(summaryTag),
            )
            .setContentIntent(contentIntent)
            .setDeleteIntent(deleteIntent)
            .setVisibility(Notification.VISIBILITY_PRIVATE)
            .setPublicVersion(publicVersion)
            .setOnlyAlertOnce(true)
            .setWhen((notice.updatedAt ?: notice.fetchedAt).toEpochMilli())
            .setCategory(Notification.CATEGORY_REMINDER)
            .setLocalOnly(true)
            .setAllowSystemGeneratedContextualActions(false)

        if (useLargeBrandIcon) {
            builder.setLargeIcon(Icon.createWithResource(context, R.mipmap.ic_collie))
        }

        if (notice.kind == NoticeKind.Decision) {
            addDecisionActions(context, builder, notice, scope)
        }
        timeoutMillis?.let(builder::setTimeoutAfter)
        return builder.build()
    }

    private fun addDecisionActions(
        context: Context,
        builder: Notification.Builder,
        notice: Notice,
        scope: String,
    ) {
        val actions = notice.pending?.notificationActions().orEmpty()
        val labels = distinctChoiceLabels(
            actions.map { it.choice },
            context.getString(R.string.decision_acknowledged),
        ) ?: return
        actions.forEachIndexed { index, action ->
            builder.addAction(
                Notification.Action.Builder(
                    null,
                    labels[index],
                    decisionActionPendingIntent(context, scope, action),
                ).setAuthenticationRequired(true).build(),
            )
        }
    }
}
