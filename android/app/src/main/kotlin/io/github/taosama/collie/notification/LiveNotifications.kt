package io.github.taosama.collie.notification

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.graphics.drawable.Icon
import android.os.Bundle
import android.provider.Settings
import android.util.Log
import io.github.taosama.collie.R
import io.github.taosama.collie.data.Dashboard
import io.github.taosama.collie.ui.Routes
import java.time.Duration
import java.time.Instant

private const val LIVE_CHANNEL = "collie_activity"
private const val REMINDER_CHANNEL = "collie_pending"
private const val LIVE_PREFIX = "collie-live/"
private const val REMINDER_PREFIX = "collie-pending/"
private const val NOTICE_ID = 1
private const val PROMOTION_REQUEST = "android.requestPromotedOngoing"
private const val LOG_TAG = "CollieNotifications"
private val renewalInterval = Duration.ofMinutes(2)

data class NotificationPermissionStatus(
    val notificationsEnabled: Boolean,
    val promotionAllowed: Boolean,
    val liveChannelVisible: Boolean,
    val ordinaryChannelVisible: Boolean,
)

private data class Publication(
    val notice: Notice,
    val live: Boolean,
    val promoted: Boolean,
    val stale: Boolean,
) {
    val expiry: Instant get() = if (live) notice.endsAt else notice.freshUntil

    fun matchesRecentlyPublished(previous: Publication): Boolean {
        val deadlineChange = Duration.between(previous.expiry, expiry)
        return !deadlineChange.isNegative && deadlineChange < renewalInterval &&
            live == previous.live && promoted == previous.promoted && stale == previous.stale &&
            notice.key == previous.notice.key && notice.route == previous.notice.route &&
            notice.privateCopy == previous.notice.privateCopy && notice.progress == previous.notice.progress &&
            notice.capsule == previous.notice.capsule && notice.pendingCount == previous.notice.pendingCount
    }
}

class LiveNotifications(context: Context) {
    private val app = context.applicationContext
    private val manager = requireNotNull(app.getSystemService(NotificationManager::class.java))
    private val preferences = NotificationPreferences(app)
    private val lastPublished = mutableMapOf<String, Publication>()

    val settings = preferences.settings

    fun setLiveEnabled(enabled: Boolean) = preferences.setLiveEnabled(enabled)

    fun setRemindersEnabled(enabled: Boolean) = preferences.setRemindersEnabled(enabled)

    fun setFollowed(id: String, isFollowed: Boolean) = preferences.setFollowed(id, isFollowed)

    fun appNotificationSettingsIntent(): Intent = settingsIntent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)

    fun promotedSettingsIntent(): Intent = settingsIntent(Settings.ACTION_APP_NOTIFICATION_PROMOTION_SETTINGS)

    private fun settingsIntent(action: String) = Intent(action).putExtra(Settings.EXTRA_APP_PACKAGE, app.packageName)

    fun permissionStatus(): NotificationPermissionStatus {
        createChannels()
        return NotificationPermissionStatus(
            notificationsEnabled = hasPermission() && manager.areNotificationsEnabled(),
            promotionAllowed = manager.canPostPromotedNotifications(),
            liveChannelVisible = channelImportance(LIVE_CHANNEL) > NotificationManager.IMPORTANCE_NONE,
            ordinaryChannelVisible = channelImportance(REMINDER_CHANNEL) > NotificationManager.IMPORTANCE_NONE,
        )
    }

    @Synchronized
    fun render(snapshot: Dashboard, scope: String): Instant? {
        val dismissed = preferences.bind(scope)
        val permission = permissionStatus()
        if (!permission.notificationsEnabled) {
            clear()
            return null
        }

        val currentSettings = settings.value
        val now = Instant.now()
        val plan = noticePlan(
            snapshot,
            currentSettings.copy(
                liveEnabled = currentSettings.liveEnabled && permission.liveChannelVisible,
                remindersEnabled = currentSettings.remindersEnabled && permission.ordinaryChannelVisible,
            ),
            now,
        ) { noticeDigest(it) in dismissed }

        val desired = buildMap {
            plan.primary?.let {
                val canPromote = permission.promotionAllowed &&
                    channelImportance(LIVE_CHANNEL) > NotificationManager.IMPORTANCE_MIN
                put(LIVE_PREFIX + scope, Publication(it, live = true, promoted = canPromote, stale = it.isStale(now)))
            }
            plan.reminders.forEach {
                val tag = REMINDER_PREFIX + noticeDigest(scope + ":" + noticeDigest(it.key))
                put(tag, Publication(it, live = false, promoted = false, stale = false))
            }
        }
        val active = activeTags()
        for (tag in (active + lastPublished.keys) - desired.keys) {
            manager.cancel(tag, NOTICE_ID)
            lastPublished.remove(tag)
        }
        for ((tag, publication) in desired) {
            val previous = lastPublished[tag]
            if (tag in active && previous != null && publication.matchesRecentlyPublished(previous)) continue
            val timeout = Duration.between(Instant.now(), publication.expiry).toMillis()
            if (timeout <= 0) continue
            if (publish(tag, buildNotification(publication, scope, now, timeout))) {
                lastPublished[tag] = publication
            }
        }
        return plan.nextChangeAt
    }

    @Synchronized
    fun clear() {
        for (tag in activeTags() + lastPublished.keys) manager.cancel(tag, NOTICE_ID)
        lastPublished.clear()
    }

    @Synchronized
    fun forgetSession() {
        clear()
        preferences.forgetSession()
    }

    private fun activeTags(): Set<String> = manager.activeNotifications.mapNotNull { posted ->
        posted.tag?.takeIf { tag ->
            posted.id == NOTICE_ID && (tag.startsWith(LIVE_PREFIX) || tag.startsWith(REMINDER_PREFIX))
        }
    }.toSet()

    private fun hasPermission() =
        app.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED

    private fun publish(tag: String, notification: Notification): Boolean {
        if (app.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            return false
        }
        return try {
            manager.notify(tag, NOTICE_ID, notification)
            true
        } catch (_: SecurityException) {
            Log.w(LOG_TAG, "Notification permission changed while posting")
            false
        }
    }

    private fun buildNotification(
        publication: Publication,
        scope: String,
        now: Instant,
        timeoutMillis: Long,
    ): Notification {
        val notice = publication.notice
        val channel = if (publication.live) LIVE_CHANNEL else REMINDER_CHANNEL
        val icon = Icon.createWithResource(app, R.drawable.ic_collie_notification)
        val isStale = publication.stale
        val public = baseBuilder(channel, icon, notice.publicCopy(now))
            .setVisibility(Notification.VISIBILITY_PUBLIC)
            .build()
        val builder = baseBuilder(channel, icon, notice.visibleCopy(now))
            .setCategory(if (publication.live) Notification.CATEGORY_PROGRESS else Notification.CATEGORY_REMINDER)
            .setContentIntent(Routes.pendingIntent(app, notice.route, scope))
            .setDeleteIntent(deleteIntent(app, scope, noticeDigest(notice.key)))
            .setVisibility(Notification.VISIBILITY_PRIVATE)
            .setPublicVersion(public)
            .setOnlyAlertOnce(true)
            .setWhen((notice.updatedAt ?: notice.fetchedAt).toEpochMilli())
            .setTimeoutAfter(timeoutMillis)
            .setOngoing(publication.live)
        if (publication.live) {
            val tracker = Icon.createWithResource(app, R.drawable.ic_collie_notification).setTint(Color.BLACK)
            builder.setStyle(progressStyle(notice.progress?.takeUnless { isStale }, tracker))
        }
        if (publication.promoted) {
            builder.setShortCriticalText(if (isStale) "待同步" else notice.capsule)
            builder.addExtras(Bundle().apply { putBoolean(PROMOTION_REQUEST, true) })
        }
        return builder.build().also { notification ->
            if (publication.promoted) {
                Log.d(LOG_TAG, "Promotable notification: ${notification.hasPromotableCharacteristics()}")
            }
        }
    }

    private fun baseBuilder(channel: String, icon: Icon, copy: NoticeCopy) = Notification.Builder(app, channel)
        .setSmallIcon(icon)
        .setContentTitle(copy.title)
        .setContentText(copy.body)
        .setShowWhen(true)
        .setColorized(false)
        .setLocalOnly(true)
        .setAllowSystemGeneratedContextualActions(false)

    private fun channelImportance(channel: String) =
        manager.getNotificationChannel(channel)?.importance ?: NotificationManager.IMPORTANCE_NONE

    private fun createChannels() {
        if (manager.getNotificationChannel(LIVE_CHANNEL) == null) {
            manager.createNotificationChannel(
                NotificationChannel(LIVE_CHANNEL, app.getString(R.string.notification_live_channel),
                    NotificationManager.IMPORTANCE_LOW).apply {
                    description = app.getString(R.string.notification_live_description)
                    lockscreenVisibility = Notification.VISIBILITY_PRIVATE
                    setShowBadge(false)
                },
            )
        }
        if (manager.getNotificationChannel(REMINDER_CHANNEL) == null) {
            manager.createNotificationChannel(
                NotificationChannel(REMINDER_CHANNEL, app.getString(R.string.notification_reminder_channel),
                    NotificationManager.IMPORTANCE_DEFAULT).apply {
                    description = app.getString(R.string.notification_reminder_description)
                    lockscreenVisibility = Notification.VISIBILITY_PRIVATE
                },
            )
        }
    }
}

private val segmentPalette = intArrayOf(0xFF426DD8.toInt(), 0xFF258766.toInt())
private const val POINT_COLOR = 0xFF858994.toInt()

private fun progressStyle(progress: MeasuredProgress?, icon: Icon): Notification.ProgressStyle {
    val style = Notification.ProgressStyle()
        .setStyledByProgress(true)
        .setProgressTrackerIcon(icon)
    if (progress == null) return style.setProgressIndeterminate(true)

    progress.segments.forEachIndexed { index, length ->
        style.addProgressSegment(
            Notification.ProgressStyle.Segment(length).setColor(segmentPalette[index % segmentPalette.size]),
        )
    }
    progress.boundaryPoints.forEach {
        style.addProgressPoint(Notification.ProgressStyle.Point(it).setColor(POINT_COLOR))
    }
    return style.setProgress(progress.completed)
}
