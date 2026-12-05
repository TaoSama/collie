package io.github.taosama.collie.notification

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.graphics.drawable.Icon
import io.github.taosama.collie.R
import io.github.taosama.collie.data.CompanionStatusCounts
import io.github.taosama.collie.ui.Routes

/** Channel id of the ongoing status notification owned by [SyncKeepAliveService]. */
internal const val KEEPALIVE_CHANNEL = "collie_keepalive"

/**
 * Pure native builder for the id=2 ongoing keep-alive notification on [KEEPALIVE_CHANNEL]
 * (`IMPORTANCE_LOW`), eliminating all custom `RemoteViews` dark cards.
 *
 * - Title is locked to `Collie 正在后台同步` across every state.
 * - When an island surface (Xiaomi `id=1` or vivo SuperX `4101`) is active, renders a compact
 *   single-line native summary.
 * - When no island surface is active (Xiaomi probe failed or vivo 4101 unavailable / 8h handoff),
 *   upgrades to native [Notification.InboxStyle] with 4-counter summary, up to 3 recent tasks,
 *   and the two R4 actions (`打开 Collie` / `看最新任务`).
 * - Obeys `#t23425`: omits `setLargeIcon` on Xiaomi so HyperOS renders the fixed App icon
 *   (`ic_collie_badge`); attaches `setLargeIcon(ic_collie)` on vivo / other ROMs.
 */
internal object KeepAliveNotificationViews {
    const val NOTIFICATION_ID = 2

    fun ensureChannel(context: Context) {
        val manager = context.getSystemService(NotificationManager::class.java)
        val channel = manager.getNotificationChannel(KEEPALIVE_CHANNEL)
            ?: NotificationChannel(
                KEEPALIVE_CHANNEL,
                context.getString(R.string.notification_keepalive_channel),
                NotificationManager.IMPORTANCE_LOW,
            ).apply {
                lockscreenVisibility = Notification.VISIBILITY_PRIVATE
                setShowBadge(false)
            }
        channel.name = context.getString(R.string.notification_keepalive_channel)
        channel.description = context.getString(R.string.notification_keepalive_description)
        manager.createNotificationChannel(channel)
    }

    fun build(
        context: Context,
        counts: CompanionStatusCounts,
        stale: Boolean = false,
        offline: Boolean = false,
        expandedFallback: Boolean = false,
        groupSummary: TaskGroupSummary = TaskGroupSummary(emptyList(), counts.inProgress, emptyList()),
        anomalyCount: Int = 0,
        exclusiveAnomalyCount: Int = 0,
        scope: String? = null,
        useLargeBrandIcon: Boolean = false,
    ): Notification {
        val title = context.getString(R.string.ka_title_syncing)
        val isIdle = !offline && !stale && counts.pendingConfirm == 0 && counts.awaitingReply == 0 &&
            counts.inProgress == 0 && anomalyCount == 0
        val body = formatSummaryLine(
            context,
            counts,
            stale = stale,
            offline = offline,
            isIdle = isIdle,
            groupSummary = groupSummary,
            exclusiveAnomalyCount = exclusiveAnomalyCount,
        )
        val publicText = context.getString(
            when {
                offline -> R.string.ka_public_offline
                stale -> R.string.ka_public_stale
                isIdle -> R.string.ka_public_idle
                else -> R.string.ka_public_running
            },
        )
        val smallIcon = Icon.createWithResource(context, R.drawable.ic_collie_notification)
        val publicVersion = Notification.Builder(context, KEEPALIVE_CHANNEL)
            .setSmallIcon(smallIcon)
            .setContentTitle(title)
            .setContentText(publicText)
            .setVisibility(Notification.VISIBILITY_PUBLIC)
            .setLocalOnly(true)
            .build()

        val contentIntent = launchIntent(context)
        val builder = Notification.Builder(context, KEEPALIVE_CHANNEL)
            .setSmallIcon(smallIcon)
            .setContentTitle(title)
            .setContentText(body)
            .setSubText(context.getString(R.string.live_summary_sync))
            .setContentIntent(contentIntent)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setVisibility(Notification.VISIBILITY_PRIVATE)
            .setPublicVersion(publicVersion)
            .setCategory(Notification.CATEGORY_SERVICE)
            .setLocalOnly(true)
            .setAllowSystemGeneratedContextualActions(false)

        if (useLargeBrandIcon) {
            builder.setLargeIcon(Icon.createWithResource(context, R.mipmap.ic_collie))
        }

        if (expandedFallback && !offline && !stale && !isIdle) {
            val inbox = Notification.InboxStyle()
                .setBigContentTitle(title)
                .setSummaryText(context.getString(R.string.live_summary_sync))
            val countsLine = if (anomalyCount > 0) {
                context.getString(
                    R.string.ka_inbox_counts_with_anomaly,
                    compactCount(counts.pendingConfirm),
                    compactCount(counts.awaitingReply),
                    compactCount(anomalyCount),
                    compactCount(counts.inProgress),
                    counts.completedToday,
                )
            } else {
                context.getString(
                    R.string.ka_inbox_counts,
                    compactCount(counts.pendingConfirm),
                    compactCount(counts.awaitingReply),
                    compactCount(counts.inProgress),
                    counts.completedToday,
                )
            }
            inbox.addLine(countsLine)
            groupSummary.recent.take(3).forEach { item ->
                inbox.addLine("· ${item.formatLine()}")
            }
            builder.setStyle(inbox)

            builder.addAction(
                Notification.Action.Builder(
                    null,
                    context.getString(R.string.ka_action_open_collie),
                    contentIntent,
                ).build(),
            )
            val latest = groupSummary.latest
            if (scope != null && latest != null) {
                builder.addAction(
                    Notification.Action.Builder(
                        null,
                        context.getString(R.string.ka_action_latest_task),
                        Routes.pendingIntent(context, latest.route, scope),
                    ).build(),
                )
            }
        }
        return builder.build()
    }

    private fun formatSummaryLine(
        context: Context,
        counts: CompanionStatusCounts,
        stale: Boolean,
        offline: Boolean,
        isIdle: Boolean,
        groupSummary: TaskGroupSummary,
        exclusiveAnomalyCount: Int,
    ): String = when {
        offline -> context.getString(R.string.ka_body_offline)
        stale -> context.getString(R.string.ka_body_stale)
        isIdle -> context.getString(
            R.string.ka_body_idle,
            counts.onlineComputers,
            counts.totalComputers,
            counts.completedToday,
        )
        counts.pendingConfirm > 0 -> context.getString(
            R.string.ka_body_pending,
            compactCount(counts.pendingConfirm),
            compactCount(counts.inProgress),
            counts.completedToday,
        )
        counts.awaitingReply > 0 -> context.getString(
            R.string.ka_body_reply,
            compactCount(counts.awaitingReply),
            compactCount(counts.inProgress),
            counts.completedToday,
        )
        exclusiveAnomalyCount > 0 -> context.getString(
            R.string.ka_body_anomaly,
            compactCount(exclusiveAnomalyCount),
            compactCount(counts.inProgress),
            counts.completedToday,
        )
        else -> {
            val headline = groupSummary.formatHeadline(
                restLabel = { context.getString(R.string.ka_group_rest, it) },
            )
            if (headline.isNotEmpty()) {
                context.getString(
                    R.string.ka_body_running_grouped,
                    compactCount(counts.inProgress),
                    headline,
                    counts.completedToday,
                )
            } else {
                context.getString(
                    R.string.ka_body_running_plain,
                    compactCount(counts.inProgress),
                    counts.completedToday,
                )
            }
        }
    }

    private fun launchIntent(context: Context): PendingIntent {
        val launch = requireNotNull(context.packageManager.getLaunchIntentForPackage(context.packageName))
        return PendingIntent.getActivity(
            context,
            NOTIFICATION_ID,
            launch,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
    }
}

internal data class BarSignature(
    val counts: List<Int>,
    val online: Int,
    val totalNodes: Int,
    val offline: Boolean,
    val stale: Boolean,
    val expandedFallback: Boolean,
    val groupHeadline: String,
    val recentTitles: List<String>,
    val anomalyCount: Int,
    val exclusiveAnomalyCount: Int,
)

internal data class KeepAliveBarState(
    val counts: CompanionStatusCounts = CompanionStatusCounts(0, 0, 0, 0, 0, 0),
    val stale: Boolean = true,
    val offline: Boolean = false,
    val expandedFallback: Boolean = false,
    val groupSummary: TaskGroupSummary = TaskGroupSummary(emptyList(), 0, emptyList()),
    val anomalyCount: Int = 0,
    val exclusiveAnomalyCount: Int = 0,
    val scope: String? = null,
) {
    fun signature(context: Context): BarSignature = BarSignature(
        counts = listOf(counts.pendingConfirm, counts.awaitingReply, counts.inProgress, counts.completedToday),
        online = counts.onlineComputers,
        totalNodes = counts.totalComputers,
        offline = offline,
        stale = stale,
        expandedFallback = expandedFallback,
        groupHeadline = groupSummary.formatHeadline(restLabel = { context.getString(R.string.ka_group_rest, it) }),
        recentTitles = groupSummary.recent.map { it.title },
        anomalyCount = anomalyCount,
        exclusiveAnomalyCount = exclusiveAnomalyCount,
    )

    fun build(context: Context, useLargeBrandIcon: Boolean): Notification =
        KeepAliveNotificationViews.build(
            context = context,
            counts = counts,
            stale = stale,
            offline = offline,
            expandedFallback = expandedFallback,
            groupSummary = groupSummary,
            anomalyCount = anomalyCount,
            exclusiveAnomalyCount = exclusiveAnomalyCount,
            scope = scope,
            useLargeBrandIcon = useLargeBrandIcon,
        )
}
