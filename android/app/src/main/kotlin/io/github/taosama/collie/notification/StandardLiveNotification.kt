package io.github.taosama.collie.notification

import android.app.Notification
import android.app.NotificationManager
import android.content.Context
import android.graphics.drawable.Icon
import android.os.Bundle
import io.github.taosama.collie.R
import io.github.taosama.collie.ui.Routes

private const val PROMOTION_REQUEST = "android.requestPromotedOngoing"
private const val ATTENTION_COLOR = 0xFFF0A24A.toInt()
private const val RUNNING_COLOR = 0xFF1D4ED8.toInt()
private const val POINT_COLOR = 0xFF858994.toInt()

private val segmentPalette = intArrayOf(RUNNING_COLOR, 0xFF13773A.toInt())

/**
 * Builds the standard-template ongoing `collie-live/<scope>` record (notification id 1) used on
 * every device where the vivo SuperX mirror is unavailable.
 *
 * The record deliberately stays on system templates — `CATEGORY_PROGRESS` with
 * [Notification.ProgressStyle] and no `setCustomContentView`/`setCustomBigContentView`. AOSP's
 * `Notification.hasPromotableCharacteristics()` withholds `FLAG_PROMOTED_ONGOING` from records
 * that carry a custom RemoteViews content view (likewise colorized records, group summaries and
 * MIN-importance channels); HyperOS's FocusPlugin only ingests promoted-ongoing records into its
 * focus/island capsule (`settings secure focus_notifs`). A black custom card on this same record
 * therefore makes the Xiaomi island disappear, so the visual layers are split by surface:
 * this carrier keeps the island alive with the shared four-counter [capsule] as the short critical
 * text on the collapsed island pill and as the lock-screen public copy, while the expanded card's
 * second line is the task subtitle resolved by `Notice.islandSubtitle()` (whitespace-collapsed and
 * truncated to one line) instead of the count capsule; the unified white wolf vector small icon is
 * used throughout. The black SuperX-style cards are the id-2 four-counter bar
 * ([KeepAliveNotificationViews], FGS-anchored) and the per-decision `collie-pending/<digest>`
 * cards ([DecisionNotificationViews]). On whitelisted OriginOS devices [VivoSuperXNotifier]
 * mirrors the same notice to the SuperX island and the caller cancels this id-1 record, so this
 * builder is not on that path.
 *
 * Decision actions stay attached so the expanded standard notification remains actionable; the
 * full black decision card is posted separately under its own tag.
 */
internal object StandardLiveNotification {

    fun build(
        context: Context,
        notice: Notice,
        scope: String,
        capsule: String,
        stale: Boolean = false,
        promoted: Boolean = canPromote(context.getSystemService(NotificationManager::class.java)),
        silent: Boolean = false,
    ): Notification {
        val smallIcon = Icon.createWithResource(context, R.drawable.ic_collie_notification)

        // The lock-screen public version is a plain standard record with generic brand copy and
        // either the count capsule or the redacted stale label; it never carries private text.
        val publicText = if (stale) {
            notice.publicCopy(stale = true).body.resolve(context)
        } else {
            capsule
        }
        val publicVersion = Notification.Builder(context, LIVE_CHANNEL)
            .setSmallIcon(smallIcon)
            .setContentTitle(context.getString(R.string.notification_brand))
            .setContentText(publicText)
            .setShowWhen(true)
            .setColorized(false)
            .setLocalOnly(true)
            .setVisibility(Notification.VISIBILITY_PUBLIC)
            .build()

        val visibleCopy = notice.visibleCopy(stale = stale)
        // Expanded second line: the task subtitle when fresh (the global four-counter capsule
        // stays on the collapsed island pill via setShortCriticalText), or the redacted stale
        // prompt once the cached snapshot passes its freshness window.
        val bodyText = if (stale) {
            visibleCopy.body.resolve(context)
        } else {
            notice.islandSubtitle().resolve(context)
        }
        val builder = Notification.Builder(context, LIVE_CHANNEL)
            .setSmallIcon(smallIcon)
            .setContentTitle(visibleCopy.title.resolve(context))
            .setContentText(bodyText)
            .setCategory(Notification.CATEGORY_PROGRESS)
            .setContentIntent(Routes.pendingIntent(context, notice.route, scope))
            .setVisibility(Notification.VISIBILITY_PRIVATE)
            .setPublicVersion(publicVersion)
            .setOnlyAlertOnce(true)
            .apply {
                if (silent) {
                    // Framework equivalent of NotificationCompat.Builder.setSilent(true): keeps
                    // recovery re-posts silent even if the user enabled sound on LIVE_CHANNEL,
                    // without marking this record as a group summary.
                    setGroup("collie-live-silent:$scope")
                    setGroupSummary(false)
                    setGroupAlertBehavior(Notification.GROUP_ALERT_SUMMARY)
                }
            }
            .setWhen((notice.updatedAt ?: notice.fetchedAt).toEpochMilli())
            .setOngoing(true)
            .setColorized(false)
            .setLocalOnly(true)
            .setAllowSystemGeneratedContextualActions(false)
            .setColor(if (!stale && notice.kind.requiresAttention) ATTENTION_COLOR else RUNNING_COLOR)
            .setStyle(progressStyle(notice.progress.takeUnless { stale }))

        if (!stale) {
            notice.pending?.let { pending ->
                pending.notificationActions().forEach { action ->
                    builder.addAction(
                        Notification.Action.Builder(
                            null,
                            action.choice ?: context.getString(R.string.decision_acknowledged),
                            decisionActionPendingIntent(context, scope, action),
                        )
                            .setAuthenticationRequired(true)
                            .apply {
                                if (action.choice == null) {
                                    setSemanticAction(Notification.Action.SEMANTIC_ACTION_MARK_AS_READ)
                                }
                            }
                            .build(),
                    )
                }
            }
        }

        if (promoted) {
            // The collapsed promoted/focus island pill reads the short critical text, so the
            // count-bearing capsule keeps the live four-counter number on the island while fresh,
            // and degrades to the redacted "待同步" label when stale.
            val shortText = if (stale) context.getString(R.string.notification_short_stale) else capsule
            builder.setShortCriticalText(shortText)
            builder.addExtras(Bundle().apply { putBoolean(PROMOTION_REQUEST, true) })
        }
        return builder.build()
    }

    internal fun canPromote(manager: NotificationManager): Boolean =
        manager.canPostPromotedNotifications() &&
            (manager.getNotificationChannel(LIVE_CHANNEL)?.importance
                ?: NotificationManager.IMPORTANCE_NONE) > NotificationManager.IMPORTANCE_MIN

    private fun progressStyle(progress: MeasuredProgress?): Notification.ProgressStyle {
        val style = Notification.ProgressStyle().setStyledByProgress(true)
        if (progress == null) return style.setProgressIndeterminate(true)

        progress.segments.forEachIndexed { index, length ->
            style.addProgressSegment(
                Notification.ProgressStyle.Segment(length)
                    .setColor(segmentPalette[index % segmentPalette.size]),
            )
        }
        progress.boundaryPoints.forEach { point ->
            style.addProgressPoint(Notification.ProgressStyle.Point(point).setColor(POINT_COLOR))
        }
        return style.setProgress(progress.completed)
    }
}
