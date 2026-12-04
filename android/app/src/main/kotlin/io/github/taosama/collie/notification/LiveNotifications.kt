package io.github.taosama.collie.notification

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.drawable.Icon
import android.os.Bundle
import android.provider.Settings
import android.util.Log
import io.github.taosama.collie.R
import io.github.taosama.collie.data.Dashboard
import io.github.taosama.collie.notification.vivo.VivoSuperXNotifier
import io.github.taosama.collie.ui.Routes
import java.time.Duration
import java.time.Instant

internal const val LIVE_CHANNEL = "collie_activity"
internal const val REMINDER_CHANNEL = "collie_pending"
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
    val expiry: Instant? get() = notice.freshUntil.takeUnless { live }

    fun matchesRecentlyPublished(previous: Publication): Boolean {
        if (copy(notice = notice.copy(fetchedAt = previous.notice.fetchedAt)) != previous) return false
        val deadline = expiry ?: return true
        val previousDeadline = previous.expiry ?: return false
        val shift = Duration.between(previousDeadline, deadline)
        return !shift.isNegative && shift < renewalInterval
    }
}

class LiveNotifications(context: Context) {
    private val app = context.applicationContext
    private val manager by lazy {
        requireNotNull(app.getSystemService(NotificationManager::class.java)).also(::createChannels)
    }
    private val preferences = NotificationPreferences(app)
    private val lastPublished = mutableMapOf<String, Publication>()
    private val freshnessWork = NotificationFreshnessWork(app)
    private val superxIsland = VivoSuperXNotifier(app)

    val settings = preferences.settings

    fun setLiveEnabled(enabled: Boolean) = preferences.setLiveEnabled(enabled)

    fun setRemindersEnabled(enabled: Boolean) = preferences.setRemindersEnabled(enabled)

    fun promotedSettingsIntent(): Intent = settingsIntent(Settings.ACTION_APP_NOTIFICATION_PROMOTION_SETTINGS)

    private fun settingsIntent(action: String) = Intent(action).putExtra(Settings.EXTRA_APP_PACKAGE, app.packageName)

    fun permissionStatus(): NotificationPermissionStatus {
        return NotificationPermissionStatus(
            notificationsEnabled = hasPermission() && manager.areNotificationsEnabled(),
            promotionAllowed = manager.canPostPromotedNotifications(),
            liveChannelVisible = notificationChannelEnabled(manager, LIVE_CHANNEL),
            ordinaryChannelVisible = notificationChannelEnabled(manager, REMINDER_CHANNEL),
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

        val active = activeTags()
        val liveTag = LIVE_PREFIX + scope
        val desired = buildMap {
            val primary = plan.primary ?: staleActivity.takeIf { !plan.canWithdrawPrimary && liveTag in active }
            primary?.let {
                val canPromote = permission.promotionAllowed &&
                    channelImportance(LIVE_CHANNEL) > NotificationManager.IMPORTANCE_MIN
                put(liveTag, Publication(it, live = true, promoted = canPromote, stale = it.isStale(now)))
            }
            plan.reminders.forEach {
                val tag = REMINDER_PREFIX + noticeDigest(scope + ":" + noticeDigest(it.key))
                put(tag, Publication(it, live = false, promoted = false, stale = false))
            }
        }
        for (tag in (active + lastPublished.keys) - desired.keys) {
            manager.cancel(tag, NOTICE_ID)
            superxIsland.cancel(tag)
            lastPublished.remove(tag)
        }
        for ((tag, publication) in desired) {
            val previous = lastPublished[tag]
            if (previous != null && publication.matchesRecentlyPublished(previous) &&
                (tag in active || superxIsland.isMirroring(tag))
            ) {
                continue
            }
            val timeout = publication.expiry?.let { Duration.between(Instant.now(), it).toMillis() }
            if (timeout != null && timeout <= 0) continue
            // On vivo OriginOS 6 with a whitelisted applicationId the primary live card is
            // mirrored to the SuperX island and the ordinary live notification is withdrawn to
            // avoid a duplicate. The adapter returns false on any unsupported device/state and
            // the standard notification path below runs unchanged.
            if (publication.live && !publication.stale &&
                superxIsland.publishLive(tag, publication.notice, scope)
            ) {
                manager.cancel(tag, NOTICE_ID)
                lastPublished[tag] = publication
                continue
            }
            if (publish(tag, buildNotification(publication, scope, timeout))) {
                lastPublished[tag] = publication
            }
        }
        // The SuperX carrier is posted under its own tag/id and is invisible to activeTags().
        // Withdraw the island whenever this render no longer mirrors a fresh primary card: the
        // primary turned stale (the ordinary "待同步" card takes over), the plan emptied, or a
        // card survived process death and the fresh snapshot no longer has a primary.
        if (desired.none { (_, publication) -> publication.live && !publication.stale }) {
            superxIsland.clear()
        }
        freshnessWork.schedule(scope, plan.nextChangeAt, now)
        return plan.nextChangeAt
    }

    @Synchronized
    fun clear() {
        for (tag in activeTags() + lastPublished.keys) manager.cancel(tag, NOTICE_ID)
        lastPublished.clear()
        freshnessWork.clear()
        superxIsland.clear()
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
        timeoutMillis: Long?,
    ): Notification {
        val notice = publication.notice
        val channel = if (publication.live) LIVE_CHANNEL else REMINDER_CHANNEL
        val genericIcon = Icon.createWithResource(app, R.drawable.ic_collie_notification)
        val stale = publication.stale
        val public = baseBuilder(channel, genericIcon, notice.publicCopy(stale))
            .setVisibility(Notification.VISIBILITY_PUBLIC)
            .build()
        val icon = if (publication.live) notice.liveIcon(stale) else genericIcon
        val builder = baseBuilder(channel, icon, notice.visibleCopy(stale))
            .setCategory(if (publication.live) Notification.CATEGORY_PROGRESS else Notification.CATEGORY_REMINDER)
            .setContentIntent(Routes.pendingIntent(app, notice.route, scope))
            .setVisibility(Notification.VISIBILITY_PRIVATE)
            .setPublicVersion(public)
            .setOnlyAlertOnce(true)
            .setWhen((notice.updatedAt ?: notice.fetchedAt).toEpochMilli())
            .setOngoing(publication.live)
        if (publication.live) {
            val progress = notice.progress?.takeUnless { stale }
            val tracker = progress?.let { LiveNoticeIcons.progress(it.completed, it.total).setTint(TRACKER_COLOR) }
            builder.setStyle(progressStyle(progress, tracker))
            builder.setColor(if (!stale && notice.kind.requiresAttention) ATTENTION_COLOR else RUNNING_COLOR)
        } else {
            builder.setDeleteIntent(deleteIntent(app, scope, noticeDigest(notice.key)))
            timeoutMillis?.let(builder::setTimeoutAfter)
        }
        if (!stale) {
            notice.pending?.let { addDecisionNotificationActions(app, builder, scope, it) }
        }
        if (publication.promoted) {
            builder.setShortCriticalText(notice.shortCriticalText(stale).resolve(app))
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
        .setContentTitle(copy.title.resolve(app))
        .setContentText(copy.body.resolve(app))
        .setShowWhen(true)
        .setColorized(false)
        .setLocalOnly(true)
        .setAllowSystemGeneratedContextualActions(false)

    private fun channelImportance(channel: String) =
        manager.getNotificationChannel(channel)?.importance ?: NotificationManager.IMPORTANCE_NONE

    private fun createChannels(manager: NotificationManager) {
        val liveName = app.getString(R.string.notification_live_channel)
        val live = manager.getNotificationChannel(LIVE_CHANNEL)
            ?: NotificationChannel(LIVE_CHANNEL, liveName, NotificationManager.IMPORTANCE_LOW).apply {
                lockscreenVisibility = Notification.VISIBILITY_PRIVATE
                setShowBadge(false)
            }
        live.name = liveName
        live.description = app.getString(R.string.notification_live_description)
        val reminderName = app.getString(R.string.notification_reminder_channel)
        val reminders = manager.getNotificationChannel(REMINDER_CHANNEL)
            ?: NotificationChannel(REMINDER_CHANNEL, reminderName, NotificationManager.IMPORTANCE_DEFAULT).apply {
                lockscreenVisibility = Notification.VISIBILITY_PRIVATE
            }
        reminders.name = reminderName
        reminders.description = app.getString(R.string.notification_reminder_description)
        manager.createNotificationChannels(listOf(live, reminders))
    }
}

// A surviving scoped notification is evidence of past activity after cache loss.
private val staleActivity = Notice(
    key = "stale",
    kind = NoticeKind.Running,
    route = Routes.home(),
    fetchedAt = Instant.EPOCH,
    updatedAt = null,
    title = "",
    summary = "",
)

private const val ATTENTION_COLOR = 0xFFF0A24A.toInt()
private const val RUNNING_COLOR = 0xFF1D4ED8.toInt()
private const val TRACKER_COLOR = 0xFF567BDF.toInt()

private fun Notice.liveIcon(stale: Boolean): Icon = when {
    stale -> LiveNoticeIcons.stale()
    kind.requiresAttention -> LiveNoticeIcons.attention()
    progress != null -> LiveNoticeIcons.progress(progress.completed, progress.total)
    kind == NoticeKind.LongTask -> LiveNoticeIcons.longTask()
    else -> LiveNoticeIcons.running()
}

private val segmentPalette = intArrayOf(RUNNING_COLOR, 0xFF13773A.toInt())
private const val POINT_COLOR = 0xFF858994.toInt()

private fun progressStyle(progress: MeasuredProgress?, icon: Icon?): Notification.ProgressStyle {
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
