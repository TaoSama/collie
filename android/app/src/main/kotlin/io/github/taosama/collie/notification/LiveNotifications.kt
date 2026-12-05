package io.github.taosama.collie.notification

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Context
import android.content.pm.PackageManager
import android.util.Log
import io.github.taosama.collie.R
import io.github.taosama.collie.data.CompanionStatusCounts
import io.github.taosama.collie.data.Dashboard
import io.github.taosama.collie.data.statusCounts
import io.github.taosama.collie.notification.vivo.VivoSuperXNotifier
import java.time.Duration
import java.time.Instant

internal const val LIVE_CHANNEL = "collie_activity"
internal const val REMINDER_CHANNEL = "collie_pending"
private const val LIVE_PREFIX = "collie-live/"
private const val REMINDER_PREFIX = "collie-pending/"
private const val NOTICE_ID = 1
private const val LOG_TAG = "CollieNotifications"
private val renewalInterval = Duration.ofMinutes(2)

/**
 * Visibility of the three surfaces this layer owns. The SuperX island manages its own vendor
 * channel inside [VivoSuperXNotifier]; the keep-alive bar and per-decision cards use the two
 * channels declared here.
 */
data class NotificationPermissionStatus(
    val notificationsEnabled: Boolean,
    val keepAliveChannelVisible: Boolean,
    val reminderChannelVisible: Boolean,
)

private data class Publication(
    val notice: Notice,
    val live: Boolean,
    /** Compact four-counter capsule text for the SuperX mirror; part of equality so a count change re-renders the island. */
    val capsule: String = "",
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

/**
 * Owns the Android notification surfaces for the paired companion:
 * 1. the ongoing four-counter keep-alive bar (id [KeepAliveNotificationViews.NOTIFICATION_ID],
 *    anchored by `SyncKeepAliveService` and refreshed on every render);
 * 2. one polished decision/session card per pending item under `collie-pending/<digest>`;
 * 3. the vivo SuperX island mirror of the freshest primary notice, with the capsule selected
 *    from the same four web-aligned counters;
 * 4. the standard-template ongoing `collie-live/<scope>` record ([StandardLiveNotification]) on
 *    every device where the SuperX mirror is unavailable. It keeps the system ProgressStyle
 *    template (no custom RemoteViews), the count-bearing capsule and the promoted-ongoing request
 *    that AOSP/HyperOS require to ingest the record into the Xiaomi focus/island capsule; the
 *    black SuperX-style card visual language is carried by the id-2 four-counter bar and the
 *    per-decision cards instead.
 */
class LiveNotifications(context: Context) {
    private val app = context.applicationContext
    private val manager by lazy {
        requireNotNull(app.getSystemService(NotificationManager::class.java)).also(::createChannels)
    }
    private val preferences = NotificationPreferences(app)
    private val lastPublished = mutableMapOf<String, Publication>()
    private val freshnessWork = NotificationFreshnessWork(app)
    private val superxIsland = VivoSuperXNotifier(app)

    @Volatile
    private var keepAliveCounts: CompanionStatusCounts = CompanionStatusCounts(0, 0, 0, 0, 0, 0)

    /** Last four-counter signature posted to the bar; skips no-op `notify` calls on unchanged renders. */
    private var lastBarSignature: List<Int>? = null

    val settings = preferences.settings

    fun setLiveEnabled(enabled: Boolean) = preferences.setLiveEnabled(enabled)

    fun setRemindersEnabled(enabled: Boolean) = preferences.setRemindersEnabled(enabled)

    fun setKeepAliveEnabled(enabled: Boolean) = preferences.setKeepAliveEnabled(enabled)

    /** Current counters for the foreground service's start notification before the first render lands. */
    fun keepAliveNotification(): Notification =
        KeepAliveNotificationViews.build(app, keepAliveCounts)

    fun permissionStatus(): NotificationPermissionStatus = NotificationPermissionStatus(
        notificationsEnabled = hasPermission() && manager.areNotificationsEnabled(),
        keepAliveChannelVisible = notificationChannelEnabled(manager, KEEPALIVE_CHANNEL),
        reminderChannelVisible = notificationChannelEnabled(manager, REMINDER_CHANNEL),
    )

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
        val counts = snapshot.statusCounts()
        publishKeepAliveBar(counts, currentSettings.keepAliveEnabled, permission.keepAliveChannelVisible)

        // The island is gated by the live toggle only; its vendor channel is created by the
        // SuperX adapter. Reminder cards additionally require their channel to be visible.
        val plan = noticePlan(
            snapshot,
            currentSettings.copy(
                remindersEnabled = currentSettings.remindersEnabled && permission.reminderChannelVisible,
            ),
            now,
        ) { noticeDigest(it) in dismissed }

        val active = activeTags()
        val liveTag = LIVE_PREFIX + scope
        val capsule = statusCapsuleText(app, counts)
        val desired = buildMap<String, Publication> {
            val primary = plan.primary
            if (primary != null && !primary.isStale(now)) {
                put(liveTag, Publication(notice = primary, live = true, capsule = capsule))
            }
            plan.reminders.forEach { notice ->
                val tag = REMINDER_PREFIX + noticeDigest(scope + ":" + noticeDigest(notice.key))
                put(tag, Publication(notice = notice, live = false))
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

            if (publication.live) {
                // On a whitelisted OriginOS 6 device the primary card is mirrored to the SuperX
                // island and the ordinary live notification is withdrawn to avoid a duplicate.
                if (superxIsland.publishLive(tag, publication.notice, scope, publication.capsule)) {
                    manager.cancel(tag, NOTICE_ID)
                    lastPublished[tag] = publication
                    continue
                }
                // The fallback carrier must stay a system standard template: a custom
                // RemoteViews content view disqualifies the record from promoted-ongoing
                // characteristics, so HyperOS never writes it into focus_notifs and the Xiaomi
                // island disappears. The black SuperX-style visuals live on the id-2 four-counter
                // bar and the collie-pending decision cards posted alongside.
                val liveNotification = StandardLiveNotification.build(
                    app,
                    publication.notice,
                    scope,
                    publication.capsule,
                )
                if (notify(tag, NOTICE_ID, liveNotification)) {
                    lastPublished[tag] = publication
                }
                continue
            }

            val notification = DecisionNotificationViews.build(
                app,
                publication.notice,
                scope,
                timeout,
                deleteIntent(app, scope, noticeDigest(publication.notice.key)),
            )
            if (notify(tag, NOTICE_ID, notification)) {
                lastPublished[tag] = publication
            }
        }
        // Withdraw the island whenever this render has no fresh primary (plan emptied, primary
        // went stale, or the live toggle is off). The adapter emits the vendor END sequence.
        if (desired.none { (_, publication) -> publication.live }) {
            superxIsland.clear()
        }
        freshnessWork.schedule(scope, plan.nextChangeAt, now)
        return plan.nextChangeAt
    }

    @Synchronized
    fun clear() {
        for (tag in activeTags() + lastPublished.keys) manager.cancel(tag, NOTICE_ID)
        manager.cancel(KeepAliveNotificationViews.NOTIFICATION_ID)
        lastPublished.clear()
        lastBarSignature = null
        freshnessWork.clear()
        superxIsland.clear()
    }

    @Synchronized
    fun forgetSession() {
        clear()
        preferences.forgetSession()
    }

    private fun publishKeepAliveBar(
        counts: CompanionStatusCounts,
        enabled: Boolean,
        channelVisible: Boolean,
    ) {
        keepAliveCounts = counts
        if (!enabled || !channelVisible) {
            // The service stop (toggle off / unpair) removes the foreground notification. Cancel
            // the bar record as well: if the ROM rejected the FGS anchor, id=2 can survive as a
            // frozen ordinary ongoing notice. Dropping the signature forces a fresh post on re-enable.
            manager.cancel(KeepAliveNotificationViews.NOTIFICATION_ID)
            lastBarSignature = null
            return
        }
        val signature = listOf(
            counts.pendingConfirm,
            counts.awaitingReply,
            counts.inProgress,
            counts.completedToday,
        )
        if (signature == lastBarSignature) return
        lastBarSignature = signature
        notify(
            null,
            KeepAliveNotificationViews.NOTIFICATION_ID,
            KeepAliveNotificationViews.build(app, counts),
        )
    }

    private fun activeTags(): Set<String> = manager.activeNotifications.mapNotNull { posted ->
        posted.tag?.takeIf { tag ->
            posted.id == NOTICE_ID && (tag.startsWith(LIVE_PREFIX) || tag.startsWith(REMINDER_PREFIX))
        }
    }.toSet()

    private fun hasPermission() =
        app.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED

    private fun notify(tag: String?, id: Int, notification: Notification): Boolean {
        if (!hasPermission()) return false
        return try {
            manager.notify(tag, id, notification)
            true
        } catch (error: SecurityException) {
            Log.w(LOG_TAG, "Notification post rejected by permission", error)
            false
        }
    }

    private fun createChannels(manager: NotificationManager) {
        KeepAliveNotificationViews.ensureChannel(app)

        val liveName = app.getString(R.string.notification_live_channel)
        val live = manager.getNotificationChannel(LIVE_CHANNEL)
            ?: NotificationChannel(
                LIVE_CHANNEL,
                liveName,
                NotificationManager.IMPORTANCE_LOW,
            ).apply {
                lockscreenVisibility = Notification.VISIBILITY_PRIVATE
                setShowBadge(false)
            }
        live.name = liveName
        live.description = app.getString(R.string.notification_live_description)
        manager.createNotificationChannel(live)

        val reminderName = app.getString(R.string.notification_reminder_channel)
        val reminders = manager.getNotificationChannel(REMINDER_CHANNEL)
            ?: NotificationChannel(
                REMINDER_CHANNEL,
                reminderName,
                NotificationManager.IMPORTANCE_DEFAULT,
            ).apply {
                lockscreenVisibility = Notification.VISIBILITY_PRIVATE
            }
        reminders.name = reminderName
        reminders.description = app.getString(R.string.notification_reminder_description)
        manager.createNotificationChannel(reminders)
    }
}
