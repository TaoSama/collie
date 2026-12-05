package io.github.taosama.collie.notification

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Context
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Bundle
import android.provider.Settings
import android.service.notification.StatusBarNotification
import android.util.Log
import org.json.JSONArray
import org.json.JSONException
import io.github.taosama.collie.R
import io.github.taosama.collie.data.CompanionStatusCounts
import io.github.taosama.collie.data.Dashboard
import io.github.taosama.collie.data.statusCounts
import io.github.taosama.collie.notification.vivo.VivoSuperXNotifier
import io.github.taosama.collie.ui.Routes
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
    val promoted: Boolean = false,
    val focusAllowed: Boolean? = null,
    val stale: Boolean = false,
    /** Compact four-counter capsule text for the island; part of equality so a count change re-renders. */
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

private data class BarSignature(
    val counts: List<Int>,
    val stale: Boolean,
)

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

/**
 * Owns the Android notification surfaces for the paired companion:
 * 1. the ongoing four-counter keep-alive bar (id [KeepAliveNotificationViews.NOTIFICATION_ID],
 *    anchored by `SyncKeepAliveService` and refreshed only while the FGS is actually running);
 * 2. one polished decision/session card per pending item under `collie-pending/<digest>`;
 * 3. the vivo SuperX island mirror of the freshest primary notice, with the capsule selected
 *    from the same four web-aligned counters;
 * 4. the standard-template ongoing `collie-live/<scope>` record ([StandardLiveNotification]) on
 *    every device where the SuperX mirror is unavailable (and as the redacted stale fallback).
 */
class LiveNotifications internal constructor(
    context: Context,
    private val nowProvider: () -> Instant = Instant::now,
    private val superxIsland: VivoSuperXNotifier = VivoSuperXNotifier(context.applicationContext),
    private val canPromoteProvider: (NotificationManager) -> Boolean = StandardLiveNotification::canPromote,
    private val focusAllowedProvider: (Context) -> Boolean? = ::queryXiaomiFocusAllowed,
    private val focusKeysProvider: (Context) -> Set<String>? = ::queryXiaomiFocusKeys,
    private val scheduleFreshness: (String, Instant?, Instant) -> Unit = NotificationFreshnessWork(
        context.applicationContext,
    )::schedule,
    private val clearFreshness: () -> Unit = NotificationFreshnessWork(
        context.applicationContext,
    )::clear,
) {
    constructor(context: Context) : this(
        context = context,
        nowProvider = Instant::now,
        superxIsland = VivoSuperXNotifier(context.applicationContext),
    )

    private val app = context.applicationContext
    private val manager by lazy {
        requireNotNull(app.getSystemService(NotificationManager::class.java)).also(::createChannels)
    }
    private val preferences = NotificationPreferences(app)
    private val lastPublished = mutableMapOf<String, Publication>()

    @Volatile
    private var keepAliveCounts: CompanionStatusCounts = CompanionStatusCounts(0, 0, 0, 0, 0, 0)

    @Volatile
    private var keepAliveStale: Boolean = true

    /** Last bar signature posted while FGS is running; skips no-op `notify` calls on unchanged renders. */
    private var lastBarSignature: BarSignature? = null

    /** True once the active id=1 record has been observed with FLAG_PROMOTED_ONGOING. */
    private var observedPromotedLive: Boolean = false

    /** One-shot guard preventing repost loops if ROM omits the reposted record from `focus_notifs`. */
    private var focusRecoveryAttempted: Boolean = false

    val settings = preferences.settings

    fun setLiveEnabled(enabled: Boolean) = preferences.setLiveEnabled(enabled)

    fun setRemindersEnabled(enabled: Boolean) = preferences.setRemindersEnabled(enabled)

    fun setKeepAliveEnabled(enabled: Boolean) = preferences.setKeepAliveEnabled(enabled)

    /** Current counters for the foreground service's start notification before the first render lands. */
    fun keepAliveNotification(): Notification =
        KeepAliveNotificationViews.build(app, keepAliveCounts, stale = keepAliveStale)

    fun permissionStatus(): NotificationPermissionStatus = NotificationPermissionStatus(
        notificationsEnabled = hasPermission() && manager.areNotificationsEnabled(),
        keepAliveChannelVisible = notificationChannelEnabled(manager, KEEPALIVE_CHANNEL),
        reminderChannelVisible = notificationChannelEnabled(manager, REMINDER_CHANNEL),
    )

    @Synchronized
    fun render(
        snapshot: Dashboard,
        scope: String,
        keepAliveRunning: Boolean = false,
        offline: Boolean = false,
    ): Instant? {
        val dismissed = preferences.bind(scope)
        val permission = permissionStatus()
        if (!permission.notificationsEnabled) {
            clear()
            return null
        }

        val currentSettings = settings.value
        val now = nowProvider()
        val counts = snapshot.statusCounts()
        val capsuleFreshUntil = capsuleFreshUntil(snapshot)
        val capsuleStale = offline || capsuleFreshUntil == null || !now.isBefore(capsuleFreshUntil)
        val countsFreshUntil = countsFreshUntil(snapshot)
        val countsStale = offline || countsFreshUntil == null || !now.isBefore(countsFreshUntil)
        val barActive = keepAliveRunning && currentSettings.keepAliveEnabled
        publishKeepAliveBar(counts, barActive, permission.keepAliveChannelVisible, countsStale)

        // The island is gated by the live toggle only; its vendor channel is created by the
        // SuperX adapter. Reminder cards additionally require their channel to be visible.
        val plan = noticePlan(
            snapshot,
            currentSettings.copy(
                remindersEnabled = currentSettings.remindersEnabled && permission.reminderChannelVisible,
            ),
            now,
        ) { noticeDigest(it) in dismissed }

        val activeRecords = activeNoticeRecords()
        val active = activeRecords.keys
        val liveTag = LIVE_PREFIX + scope
        val activeLive = activeRecords[liveTag]
        val currentlyPromoted = activeLive != null &&
            (activeLive.notification.flags and Notification.FLAG_PROMOTED_ONGOING) != 0
        if (currentlyPromoted) observedPromotedLive = true
        val capsule = if (capsuleStale) {
            app.getString(R.string.notification_short_stale)
        } else {
            statusCapsuleText(app, counts)
        }
        val canPromote = canPromoteProvider(manager)
        val focusAllowed = focusAllowedProvider(app)
        val focusKeys = if (focusAllowed == true) focusKeysProvider(app) else null
        val inFocusList = activeLive?.let { sbn -> focusKeys?.let { sbn.key in it } }
        if (inFocusList == true || focusAllowed == false) focusRecoveryAttempted = false
        val desired = buildMap<String, Publication> {
            val primary = plan.primary ?: staleActivity.takeIf {
                !plan.canWithdrawPrimary && (liveTag in active || superxIsland.isMirroring(liveTag))
            }
            if (primary != null) {
                put(
                    liveTag,
                    Publication(
                        notice = primary,
                        live = true,
                        promoted = canPromote,
                        focusAllowed = focusAllowed,
                        stale = primary.isStale(now),
                        capsule = capsule,
                    ),
                )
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
            if (tag == liveTag) {
                observedPromotedLive = false
                focusRecoveryAttempted = false
            }
        }
        for ((tag, publication) in desired) {
            val previous = lastPublished[tag]
            val activeMatch = if (publication.stale) {
                tag in active
            } else {
                tag in active || superxIsland.isMirroring(tag)
            }
            val lostObservedPromotion = publication.live &&
                !publication.stale &&
                publication.promoted &&
                publication.focusAllowed == true &&
                tag in active &&
                observedPromotedLive &&
                !currentlyPromoted
            val missingFromXiaomiFocus = inFocusList == false && !focusRecoveryAttempted
            val focusRecovered = publication.live &&
                !publication.stale &&
                publication.promoted &&
                publication.focusAllowed == true &&
                tag in active &&
                !superxIsland.isMirroring(tag) &&
                (previous?.focusAllowed == false || lostObservedPromotion || missingFromXiaomiFocus)
            if (!focusRecovered &&
                previous != null &&
                publication.matchesRecentlyPublished(previous) &&
                activeMatch
            ) {
                continue
            }
            val timeout = publication.expiry?.let { Duration.between(now, it).toMillis() }
            if (timeout != null && timeout <= 0) continue

            if (publication.live) {
                // On a whitelisted OriginOS 6 device the fresh primary card is mirrored to the
                // SuperX island and the ordinary live notification is withdrawn to avoid a
                // duplicate. Stale notices leave SuperX and fall back to the redacted carrier.
                if (!publication.stale &&
                    superxIsland.publishLive(tag, publication.notice, scope, publication.capsule)
                ) {
                    manager.cancel(tag, NOTICE_ID)
                    lastPublished[tag] = publication
                    observedPromotedLive = false
                    focusRecoveryAttempted = false
                    continue
                }
                if (publication.stale) superxIsland.cancel(tag)
                val liveNotification = StandardLiveNotification.build(
                    app,
                    publication.notice,
                    scope,
                    publication.capsule,
                    stale = publication.stale,
                    promoted = publication.promoted,
                    silent = focusRecovered || (previous?.promoted == false && publication.promoted),
                )
                if (focusRecovered) {
                    observedPromotedLive = false
                    focusRecoveryAttempted = true
                    manager.cancel(tag, NOTICE_ID)
                }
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
        if (desired.none { (_, publication) -> publication.live && !publication.stale }) {
            superxIsland.clear()
        }
        val capsuleDeadline = capsuleFreshUntil?.takeIf {
            desired[liveTag]?.stale == false && !offline && now.isBefore(it)
        }
        val keepAliveDeadline = countsFreshUntil?.takeIf { barActive && !offline && now.isBefore(it) }
        val nextChangeAt = listOfNotNull(plan.nextChangeAt, capsuleDeadline, keepAliveDeadline).minOrNull()
        scheduleFreshness(scope, nextChangeAt, now)
        return nextChangeAt
    }

    @Synchronized
    fun clear() {
        for (tag in activeTags() + lastPublished.keys) manager.cancel(tag, NOTICE_ID)
        manager.cancel(KeepAliveNotificationViews.NOTIFICATION_ID)
        lastPublished.clear()
        lastBarSignature = null
        observedPromotedLive = false
        focusRecoveryAttempted = false
        keepAliveStale = true
        clearFreshness()
        superxIsland.clear()
    }

    @Synchronized
    fun forgetSession() {
        clear()
        preferences.forgetSession()
    }

    /** Freshness of the three feeds that drive the island count capsule (pending / blocked / tasks). */
    private fun capsuleFreshUntil(snapshot: Dashboard): Instant? {
        val pendingAt = snapshot.pendingFetchedAt ?: return null
        val stateAt = snapshot.stateFetchedAt ?: return null
        val tasksAt = snapshot.tasksFetchedAt ?: return null
        return minOf(pendingAt, stateAt, tasksAt).plus(noticeFreshness)
    }

    /** Freshness of all four feeds displayed on the id=2 bar (adding completedToday). */
    private fun countsFreshUntil(snapshot: Dashboard): Instant? {
        val activeAt = capsuleFreshUntil(snapshot) ?: return null
        val completedAt = snapshot.completedFetchedAt ?: return null
        return minOf(activeAt, completedAt.plus(noticeFreshness))
    }

    private fun publishKeepAliveBar(
        counts: CompanionStatusCounts,
        active: Boolean,
        channelVisible: Boolean,
        stale: Boolean,
    ) {
        keepAliveCounts = counts
        keepAliveStale = stale
        if (!active || !channelVisible) {
            // Only publish id=2 while the keep-alive FGS is actually running; if a background
            // FGS start was rejected or the switch is off, cancel any stray ordinary record so
            // it cannot sit frozen in the shade masquerading as an active keep-alive connection.
            manager.cancel(KeepAliveNotificationViews.NOTIFICATION_ID)
            lastBarSignature = null
            return
        }
        val signature = BarSignature(
            counts = listOf(
                counts.pendingConfirm,
                counts.awaitingReply,
                counts.inProgress,
                counts.completedToday,
            ),
            stale = stale,
        )
        if (signature == lastBarSignature) return
        lastBarSignature = signature
        notify(
            null,
            KeepAliveNotificationViews.NOTIFICATION_ID,
            KeepAliveNotificationViews.build(app, counts, stale = stale),
        )
    }

    private fun activeTags(): Set<String> = activeNoticeRecords().keys

    private fun activeNoticeRecords(): Map<String, StatusBarNotification> = buildMap {
        manager.activeNotifications.forEach { posted ->
            val tag = posted.tag
            if (tag != null && posted.id == NOTICE_ID &&
                (tag.startsWith(LIVE_PREFIX) || tag.startsWith(REMINDER_PREFIX))
            ) {
                put(tag, posted)
            }
        }
    }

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

/**
 * Queries HyperOS Focus Notification permission (`canShowFocus`) when the device exposes the
 * Xiaomi focus protocol setting; returns null on non-Xiaomi devices or on provider failure.
 */
internal fun queryXiaomiFocusAllowed(context: Context): Boolean? = try {
    val resolver = context.contentResolver
    val protocol = Settings.System.getInt(resolver, "notification_focus_protocol", 0)
    if (protocol <= 0) {
        null
    } else {
        val args = Bundle().apply { putString("package", context.packageName) }
        resolver.call(
            Uri.parse("content://miui.statusbar.notification.public"),
            "canShowFocus",
            null,
            args,
        )?.getBoolean("canShowFocus", false)
    }
} catch (_: RuntimeException) {
    null
}

/**
 * Reads HyperOS's active focus notification key list (`Settings.Secure["focus_notifs"]`) on
 * focus-protocol devices so recovery detects a record dropped from the island even when Focus
 * was toggled OFF and back ON without any intermediate render. Returns null when unavailable.
 */
internal fun queryXiaomiFocusKeys(context: Context): Set<String>? = try {
    val resolver = context.contentResolver
    if (Settings.System.getInt(resolver, "notification_focus_protocol", 0) <= 0) {
        null
    } else {
        val raw = Settings.Secure.getString(resolver, "focus_notifs") ?: return null
        val array = JSONArray(raw)
        buildSet(array.length()) {
            for (i in 0 until array.length()) {
                array.optString(i).takeIf { it.isNotEmpty() }?.let(::add)
            }
        }
    }
} catch (_: JSONException) {
    null
} catch (_: RuntimeException) {
    null
}
