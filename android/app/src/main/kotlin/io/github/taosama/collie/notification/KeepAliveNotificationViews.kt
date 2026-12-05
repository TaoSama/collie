package io.github.taosama.collie.notification

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.widget.RemoteViews
import androidx.core.content.ContextCompat
import io.github.taosama.collie.R
import io.github.taosama.collie.data.CompanionStatusCounts

/** Channel id of the ongoing four-counter status bar owned by [SyncKeepAliveService]. */
internal const val KEEPALIVE_CHANNEL = "collie_keepalive"

/**
 * Builds the polished ongoing status notification on the shared near-black SuperX-style card:
 * brand tile with the pure wolf mark, the shared count capsule in a brand-blue pill, and four
 * colour-coded counter cells (待确认 / 待回复 / 进行中 / 已完成) whose active colours follow the
 * dark Compose tokens. The same notification id is used by the foreground service start and by
 * every render update, so the bar stays live without stacking notifications.
 */
internal object KeepAliveNotificationViews {
    const val NOTIFICATION_ID = 2

    /** Creates (or refreshes the localised name/description of) the low-importance status channel. */
    fun ensureChannel(context: Context) {
        val manager = context.getSystemService(NotificationManager::class.java)
        val channel = manager.getNotificationChannel(KEEPALIVE_CHANNEL)
            ?: NotificationChannel(
                KEEPALIVE_CHANNEL,
                context.getString(R.string.notification_keepalive_channel),
                NotificationManager.IMPORTANCE_LOW,
            ).apply {
                lockscreenVisibility = Notification.VISIBILITY_PUBLIC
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
    ): Notification {
        // The capsule is a fixed brand-blue pill with white text; when offline or past the
        // freshness window it degrades to "待同步" so cached counts cannot masquerade as live.
        val capsuleText = if (stale) {
            context.getString(R.string.notification_short_stale)
        } else {
            statusCapsuleText(context, counts)
        }
        val contentText = if (stale) {
            context.getString(R.string.notification_stale_short_description)
        } else {
            capsuleText
        }
        val contentIntent = launchIntent(context)
        val collapsed = bindCard(
            context,
            R.layout.ka_keepalive_counts_collapsed,
            counts,
            capsuleText,
            contentIntent,
        )
        val expanded = bindCard(
            context,
            R.layout.ka_keepalive_counts,
            counts,
            capsuleText,
            contentIntent,
        )

        return Notification.Builder(context, KEEPALIVE_CHANNEL)
            .setSmallIcon(R.drawable.ic_collie_notification)
            .setContentTitle(context.getString(R.string.notification_brand))
            .setContentText(contentText)
            .setCustomContentView(collapsed)
            .setCustomBigContentView(expanded)
            .setContentIntent(contentIntent)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setVisibility(Notification.VISIBILITY_PUBLIC)
            .setCategory(Notification.CATEGORY_SERVICE)
            .setLocalOnly(true)
            .build()
    }

    private fun bindCard(
        context: Context,
        layoutRes: Int,
        counts: CompanionStatusCounts,
        capsuleText: String,
        contentIntent: PendingIntent,
    ): RemoteViews = RemoteViews(context.packageName, layoutRes).apply {
        bindCount(context, this, R.id.ka_pending_count, counts.pendingConfirm, R.color.nc_dark_pending)
        bindCount(context, this, R.id.ka_reply_count, counts.awaitingReply, R.color.nc_dark_reply)
        bindCount(context, this, R.id.ka_running_count, counts.inProgress, R.color.nc_dark_running)
        bindCount(context, this, R.id.ka_done_count, counts.completedToday, R.color.nc_dark_ok)
        setTextViewText(R.id.ka_capsule, capsuleText)
        setOnClickPendingIntent(R.id.ka_root, contentIntent)
    }

    /** Launcher intent reused as the bar's tap target; request code stays stable for PI reuse. */
    private fun launchIntent(context: Context): PendingIntent {
        val launch = requireNotNull(context.packageManager.getLaunchIntentForPackage(context.packageName))
        return PendingIntent.getActivity(
            context,
            NOTIFICATION_ID,
            launch,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
    }

    private fun bindCount(
        context: Context,
        views: RemoteViews,
        viewId: Int,
        value: Int,
        activeColorRes: Int,
    ) {
        views.setTextViewText(viewId, compactCount(value))
        val colorRes = if (value > 0) activeColorRes else R.color.nc_dark_fg3
        views.setTextColor(viewId, ContextCompat.getColor(context, colorRes))
    }
}
