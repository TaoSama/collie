package io.github.taosama.collie.notification

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Context
import android.content.pm.PackageManager
import android.service.notification.StatusBarNotification
import android.util.Log
import io.github.taosama.collie.R
import io.github.taosama.collie.data.CompanionStatusCounts
import io.github.taosama.collie.data.Dashboard
import io.github.taosama.collie.data.statusCounts
import io.github.taosama.collie.diagnostics.PhoneRom
import io.github.taosama.collie.diagnostics.deviceRom
import io.github.taosama.collie.notification.vivo.SuperXPublishOutcome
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
 * Owns the Direction B Android notification surfaces (all existing channel IDs and importances
 * unchanged):
 * 1. Focus island carrier: vivo SuperX 4101 on whitelisted OriginOS 6, or Xiaomi `collie-live/<scope>`
 *    `BigTextStyle` when `canPromote` is true (withdrawn when probe fails, leaving no ordinary id=1).
 * 2. Independent native `BigTextStyle` reminders (`collie-pending/<digest>`) for pending decisions,
 *    active blocked replies, and vivo 10s-window / degraded new-anomaly fallbacks.
 * 3. Native ongoing id=2 sync notification (`Collie 正在后台同步`), switching cleanly between compact
 *    single-line (when an island is active) and full `InboxStyle` (when falling back / handed off).
 */
class LiveNotifications internal constructor(
    context: Context,
    private val nowProvider: () -> Instant = Instant::now,
    private val superxIsland: VivoSuperXNotifier = VivoSuperXNotifier(context.applicationContext),
    private val canPromoteProvider: (NotificationManager) -> Boolean = StandardLiveNotification::canPromote,
    private val focusAllowedProvider: (Context) -> Boolean? = ::queryXiaomiFocusAllowed,
    private val focusKeysProvider: (Context) -> Set<String>? = ::queryXiaomiFocusKeys,
    private val romProvider: () -> PhoneRom = ::deviceRom,
    private val stateEntered: StateEnteredStore = StateEnteredStore(context.applicationContext),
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
    private var lastPrimaryBoundaryKey: String? = null

    @Volatile private var barState = KeepAliveBarState()

    private var lastBarSignature: BarSignature? = null
    private var observedPromotedLive: Boolean = false
    private var focusRecoveryAttempted: Boolean = false

    val settings = preferences.settings

    fun setLiveEnabled(enabled: Boolean) = preferences.setLiveEnabled(enabled)
    fun setRemindersEnabled(enabled: Boolean) = preferences.setRemindersEnabled(enabled)
    fun setKeepAliveEnabled(enabled: Boolean) = preferences.setKeepAliveEnabled(enabled)

    private fun useLargeBrandIcon(): Boolean {
        val rom = romProvider()
        // Obey #t23425: Xiaomi ordinary notifications keep the fixed App icon (no paw-less largeIcon).
        return rom != PhoneRom.HYPER_OS && rom != PhoneRom.MIUI
    }

    /** Current ongoing FGS notification before the first render lands. */
    fun keepAliveNotification(): Notification = barState.build(app, useLargeBrandIcon())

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
        val anomalyEnteredAt = stateEntered.sync(scope, snapshot.anomalyKeys(), now)
        val remindersAllowed = currentSettings.remindersEnabled && permission.reminderChannelVisible

        val plan = noticePlan(
            snapshot = snapshot,
            settings = currentSettings.copy(remindersEnabled = remindersAllowed),
            now = now,
            anomalyEnteredAt = anomalyEnteredAt,
        ) { noticeDigest(it) in dismissed }

        val activeRecords = activeNoticeRecords()
        val active = activeRecords.keys
        val liveTag = LIVE_PREFIX + scope
        val activeLive = activeRecords[liveTag]
        val currentlyPromoted = activeLive != null &&
            (activeLive.notification.flags and Notification.FLAG_PROMOTED_ONGOING) != 0
        if (currentlyPromoted) observedPromotedLive = true

        val canPromote = canPromoteProvider(manager)
        val promoteLive = canPromote && romProvider() != PhoneRom.ORIGIN_OS
        val focusAllowed = focusAllowedProvider(app)
        val focusKeys = if (focusAllowed == true) focusKeysProvider(app) else null
        val inFocusList = activeLive?.let { sbn -> focusKeys?.let { sbn.key in it } }
        if (inFocusList == true || focusAllowed == false) focusRecoveryAttempted = false

        val capsule = if (capsuleStale) {
            app.getString(R.string.notification_short_stale)
        } else {
            statusCapsuleText(
                app,
                counts,
                exclusiveAnomalyCount = plan.exclusiveAnomalies.size,
                totalAnomalyCount = plan.totalAnomalyCount,
            )
        }

        // Step 1: Host island surface first so id=2 knows whether an island is active and reminders
        // know whether vivo 4101 is inside its 10s throttle window or handed off.
        var islandHostingActive = false
        var vivoFallbackForAnomaly = false
        val desiredLive: Publication? = plan.primary
            ?.takeIf { !offline && !capsuleStale && !it.isStale(now) }
            ?.let { primary ->
                Publication(
                    notice = primary,
                    live = true,
                    promoted = promoteLive,
                    focusAllowed = focusAllowed,
                    stale = false,
                    capsule = capsule,
                )
            }

        if (desiredLive == null) {
            manager.cancel(liveTag, NOTICE_ID)
            lastPublished.remove(liveTag)
            observedPromotedLive = false
            focusRecoveryAttempted = false
            if (offline || capsuleStale) {
                superxIsland.withdrawTransient()
            } else if (plan.canWithdrawPrimary) {
                superxIsland.onIdleBoundary()
                lastPrimaryBoundaryKey = null
            }
        } else {
            val previous = lastPublished[liveTag]
            val primary = desiredLive.notice
            val isNewBoundary = primary.kind in setOf(NoticeKind.Decision, NoticeKind.Session, NoticeKind.Anomaly) &&
                primary.key != lastPrimaryBoundaryKey
            val superxHint = superXHint(primary, counts)
            val superxOutcome = if (
                previous != null &&
                desiredLive.matchesRecentlyPublished(previous) &&
                superxIsland.isMirroring(liveTag) &&
                !superxIsland.isSessionExpiredOrDue(scope, now)
            ) {
                SuperXPublishOutcome.POSTED
            } else {
                superxIsland.publishLive(
                    tag = liveTag,
                    notice = primary,
                    scope = scope,
                    capsule = desiredLive.capsule,
                    hint = superxHint,
                    isNewActivityBoundary = isNewBoundary,
                    now = now,
                )
            }
            when (superxOutcome) {
                SuperXPublishOutcome.POSTED -> {
                    manager.cancel(liveTag, NOTICE_ID)
                    lastPublished[liveTag] = desiredLive
                    lastPrimaryBoundaryKey = primary.key
                    observedPromotedLive = false
                    focusRecoveryAttempted = false
                    islandHostingActive = true
                }
                SuperXPublishOutcome.THROTTLED -> {
                    manager.cancel(liveTag, NOTICE_ID)
                    lastPrimaryBoundaryKey = primary.key
                    observedPromotedLive = false
                    focusRecoveryAttempted = false
                    islandHostingActive = true
                    vivoFallbackForAnomaly = true
                }
                SuperXPublishOutcome.DEGRADED -> {
                    // Supported vivo whitelist 4101 handed off (8h ceiling) or degraded: never
                    // fall through to ordinary id=1 even if canPromote is true; hand off directly
                    // to id=2 InboxStyle and enable independent fallback reminders for anomalies.
                    manager.cancel(liveTag, NOTICE_ID)
                    lastPublished.remove(liveTag)
                    observedPromotedLive = false
                    focusRecoveryAttempted = false
                    islandHostingActive = false
                    vivoFallbackForAnomaly = true
                }
                SuperXPublishOutcome.UNSUPPORTED -> {
                    // OriginOS does not render standard Android 16 promoted id=1 as an island
                    // (vivo only hosts islands via SuperX 4101). When keep-alive id=2 is active,
                    // withdraw id=1 so id=2 upgrades to full native InboxStyle without duplicates;
                    // when keep-alive is off (no id=2), keep a non-promoted native BigTextStyle
                    // id=1 so running tasks remain visible.
                    if (promoteLive || !barActive) {
                        val lostObservedPromotion = promoteLive &&
                            liveTag in active &&
                            desiredLive.focusAllowed == true &&
                            observedPromotedLive &&
                            !currentlyPromoted
                        val missingFromXiaomiFocus = promoteLive && inFocusList == false && !focusRecoveryAttempted
                        val focusRecovered = promoteLive &&
                            desiredLive.focusAllowed == true &&
                            liveTag in active &&
                            (previous?.focusAllowed == false || lostObservedPromotion || missingFromXiaomiFocus)
                        val unchanged = !focusRecovered &&
                            previous != null &&
                            desiredLive.matchesRecentlyPublished(previous) &&
                            liveTag in active
                        if (!unchanged) {
                            val liveNotification = StandardLiveNotification.build(
                                context = app,
                                notice = primary,
                                scope = scope,
                                capsule = desiredLive.capsule,
                                counts = counts,
                                stale = false,
                                promoted = promoteLive,
                                silent = focusRecovered || previous?.promoted == false,
                            )
                            if (focusRecovered) {
                                observedPromotedLive = false
                                focusRecoveryAttempted = true
                                manager.cancel(liveTag, NOTICE_ID)
                            }
                            if (notify(liveTag, NOTICE_ID, liveNotification)) {
                                lastPublished[liveTag] = desiredLive
                                lastPrimaryBoundaryKey = primary.key
                            }
                        }
                        islandHostingActive = promoteLive &&
                            (liveTag in active || lastPublished[liveTag] == desiredLive)
                    } else {
                        // Probe failed / promotion disabled: withdraw id=1 completely so id=2
                        // upgrades to the full native InboxStyle without leaving a duplicate id=1.
                        manager.cancel(liveTag, NOTICE_ID)
                        lastPublished.remove(liveTag)
                        observedPromotedLive = false
                        focusRecoveryAttempted = false
                        islandHostingActive = false
                    }
                }
            }
        }

        // Step 2: Independent native BigTextStyle reminders (including vivo 10s-window / degraded
        // fallback for new exclusive anomalies).
        val desiredReminders = buildMap<String, Publication> {
            plan.reminders.forEach { notice ->
                val tag = REMINDER_PREFIX + noticeDigest(scope + ":" + noticeDigest(notice.key))
                put(tag, Publication(notice = notice, live = false))
            }
            if (remindersAllowed && vivoFallbackForAnomaly && !offline && !capsuleStale) {
                plan.exclusiveAnomalies
                    .filter { !it.isStale(now) && noticeDigest(it.key) !in dismissed }
                    .forEach { anomaly ->
                        val tag = REMINDER_PREFIX + noticeDigest(scope + ":" + noticeDigest(anomaly.key))
                        put(tag, Publication(notice = anomaly, live = false))
                    }
            }
        }
        val activeReminderTags = active.filter { it.startsWith(REMINDER_PREFIX) }.toSet()
        val trackedReminderTags = lastPublished.keys.filter { it.startsWith(REMINDER_PREFIX) }.toSet()
        for (tag in (activeReminderTags + trackedReminderTags) - desiredReminders.keys) {
            manager.cancel(tag, NOTICE_ID)
            lastPublished.remove(tag)
        }
        val largeBrandIcon = useLargeBrandIcon()
        for ((tag, publication) in desiredReminders) {
            val previous = lastPublished[tag]
            if (previous != null && publication.matchesRecentlyPublished(previous) && tag in active) continue
            val timeout = publication.expiry?.let { Duration.between(now, it).toMillis() }
            if (timeout != null && timeout <= 0) continue
            val notification = DecisionNotificationViews.build(
                context = app,
                notice = publication.notice,
                scope = scope,
                timeoutMillis = timeout,
                deleteIntent = deleteIntent(app, scope, noticeDigest(publication.notice.key)),
                useLargeBrandIcon = largeBrandIcon,
            )
            if (notify(tag, NOTICE_ID, notification)) {
                lastPublished[tag] = publication
            }
        }

        // Step 3: Publish id=2 ongoing native sync notification LAST with exact islandHostingActive.
        val nextBar = KeepAliveBarState(
            counts = counts,
            stale = countsStale,
            offline = offline,
            expandedFallback = !islandHostingActive,
            groupSummary = plan.groupSummary,
            anomalyCount = plan.totalAnomalyCount,
            exclusiveAnomalyCount = plan.exclusiveAnomalies.size,
            scope = scope,
        )
        publishKeepAliveBar(nextBar, barActive, permission.keepAliveChannelVisible, largeBrandIcon)

        val capsuleDeadline = capsuleFreshUntil?.takeIf { desiredLive != null && !offline && now.isBefore(it) }
        val keepAliveDeadline = countsFreshUntil?.takeIf { barActive && !offline && now.isBefore(it) }
        val superxDeadline = superxIsland.nextScheduledAt(scope, now)
        val nextChangeAt = listOfNotNull(plan.nextChangeAt, capsuleDeadline, keepAliveDeadline, superxDeadline)
            .minOrNull()
        scheduleFreshness(scope, nextChangeAt, now)
        return nextChangeAt
    }

    @Synchronized
    fun clear() {
        for (tag in activeTags() + lastPublished.keys) manager.cancel(tag, NOTICE_ID)
        manager.cancel(KeepAliveNotificationViews.NOTIFICATION_ID)
        lastPublished.clear()
        lastBarSignature = null
        lastPrimaryBoundaryKey = null
        observedPromotedLive = false
        focusRecoveryAttempted = false
        barState = KeepAliveBarState()
        clearFreshness()
        superxIsland.clear()
        stateEntered.clear()
    }

    @Synchronized
    fun forgetSession() {
        clear()
        preferences.forgetSession()
    }

    private fun superXHint(primary: Notice, counts: CompanionStatusCounts): String = when (primary.kind) {
        NoticeKind.Session -> app.getString(R.string.live_reply_hint)
        NoticeKind.Anomaly -> app.getString(R.string.live_anomaly_hint)
        NoticeKind.Running, NoticeKind.LongTask, NoticeKind.Workflow -> app.getString(
            R.string.live_superx_footer,
            counts.completedToday,
            counts.onlineComputers,
            counts.totalComputers,
        )
        NoticeKind.Decision -> app.getString(R.string.notification_look)
    }

    private fun capsuleFreshUntil(snapshot: Dashboard): Instant? {
        val pendingAt = snapshot.pendingFetchedAt ?: return null
        val stateAt = snapshot.stateFetchedAt ?: return null
        val tasksAt = snapshot.tasksFetchedAt ?: return null
        return minOf(pendingAt, stateAt, tasksAt).plus(noticeFreshness)
    }

    private fun countsFreshUntil(snapshot: Dashboard): Instant? {
        val activeAt = capsuleFreshUntil(snapshot) ?: return null
        val completedAt = snapshot.completedFetchedAt ?: return null
        return minOf(activeAt, completedAt.plus(noticeFreshness))
    }

    private fun publishKeepAliveBar(
        state: KeepAliveBarState,
        active: Boolean,
        channelVisible: Boolean,
        useLargeBrandIcon: Boolean,
    ) {
        barState = state
        if (!active || !channelVisible) {
            manager.cancel(KeepAliveNotificationViews.NOTIFICATION_ID)
            lastBarSignature = null
            return
        }
        val signature = state.signature(app)
        if (signature == lastBarSignature) return
        // Only commit lastBarSignature after notify() actually succeeds.
        if (notify(null, KeepAliveNotificationViews.NOTIFICATION_ID, state.build(app, useLargeBrandIcon))) {
            lastBarSignature = signature
        }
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
            ?: NotificationChannel(LIVE_CHANNEL, liveName, NotificationManager.IMPORTANCE_LOW).apply {
                lockscreenVisibility = Notification.VISIBILITY_PRIVATE
                setShowBadge(false)
            }
        live.name = liveName
        live.description = app.getString(R.string.notification_live_description)
        manager.createNotificationChannel(live)

        val reminderName = app.getString(R.string.notification_reminder_channel)
        val reminders = manager.getNotificationChannel(REMINDER_CHANNEL)
            ?: NotificationChannel(REMINDER_CHANNEL, reminderName, NotificationManager.IMPORTANCE_DEFAULT).apply {
                lockscreenVisibility = Notification.VISIBILITY_PRIVATE
            }
        reminders.name = reminderName
        reminders.description = app.getString(R.string.notification_reminder_description)
        manager.createNotificationChannel(reminders)
    }
}
