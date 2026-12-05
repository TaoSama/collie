package io.github.taosama.collie.notification

import android.Manifest
import android.app.Application
import android.app.Notification
import android.app.NotificationManager
import android.provider.Settings
import android.widget.FrameLayout
import android.widget.TextView
import io.github.taosama.collie.R
import io.github.taosama.collie.data.Dashboard
import io.github.taosama.collie.data.PendingDecision
import io.github.taosama.collie.data.TaskItem
import io.github.taosama.collie.notification.vivo.VivoSuperX
import io.github.taosama.collie.notification.vivo.VivoSuperXNotifier
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows
import org.robolectric.annotation.Config
import java.time.Duration
import java.time.Instant

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], application = Application::class)
class LiveNotificationsTest {

    private val app get() = RuntimeEnvironment.getApplication()
    private val manager get() = app.getSystemService(NotificationManager::class.java)
    private val scope = "c".repeat(64)
    private val liveTag = "collie-live/$scope"
    private val start = Instant.parse("2026-12-06T03:00:00Z")

    @Before
    fun grantNotificationPermission() {
        Shadows.shadowOf(app).grantPermissions(Manifest.permission.POST_NOTIFICATIONS)
    }

    private fun inactiveSuperX(): VivoSuperXNotifier = VivoSuperXNotifier(
        context = app,
        supportProbe = { false },
    )

    private fun activeLive(): Notification? =
        manager.activeNotifications.firstOrNull { it.tag == liveTag && it.id == 1 }?.notification

    private fun activeKeepAlive(): Notification? =
        manager.activeNotifications.firstOrNull { it.tag == null && it.id == KeepAliveNotificationViews.NOTIFICATION_ID }?.notification

    @Test
    fun freshLiveNoticeDegradesToRedactedStaleAndWithdrawsOnlyOnAuthoritativeClear() {
        var now = start
        val notifications = LiveNotifications(
            context = app,
            nowProvider = { now },
            superxIsland = inactiveSuperX(),
            canPromoteProvider = { true },
            scheduleFreshness = { _, _, _ -> },
            clearFreshness = {},
        )

        val freshSnapshot = Dashboard(
            pending = listOf(PendingDecision("e42", summary = "确认发版", at = start, check = true)),
            tasks = listOf(TaskItem("tasks/a.md", title = "任务 A", status = "work", updatedAt = start)),
            openTaskCount = 1,
            pendingFetchedAt = start,
            stateFetchedAt = start,
            tasksFetchedAt = start,
            completedFetchedAt = start,
        )

        // 1. Fresh render posts real decision copy on id=1 and fresh counts capsule on id=2.
        notifications.render(freshSnapshot, scope, keepAliveRunning = true, offline = false)
        val freshLive = requireNotNull(activeLive())
        assertEquals("确认发版", freshLive.extras.getCharSequence(Notification.EXTRA_TITLE)?.toString())
        assertEquals(1, freshLive.actions?.size)
        val freshBar = requireNotNull(activeKeepAlive())
        val freshBarRoot = requireNotNull(freshBar.contentView).apply(app, FrameLayout(app))
        assertEquals(
            app.getString(R.string.ka_capsule_pending, 1),
            freshBarRoot.findViewById<TextView>(R.id.ka_capsule).text.toString(),
        )

        // 2. Past the 20-minute freshness boundary: id=1 stays posted as redacted "待同步" with
        //    no actions; id=2 capsule switches to "待同步" so cached counts do not look live.
        now = start.plus(noticeFreshness).plusSeconds(1)
        notifications.render(freshSnapshot, scope, keepAliveRunning = true, offline = false)
        val staleLive = requireNotNull(activeLive())
        assertEquals(
            app.getString(R.string.notification_stale_title),
            staleLive.extras.getCharSequence(Notification.EXTRA_TITLE)?.toString(),
        )
        assertEquals(
            app.getString(R.string.notification_stale_description),
            staleLive.extras.getCharSequence(Notification.EXTRA_TEXT)?.toString(),
        )
        assertTrue(staleLive.actions.isNullOrEmpty())
        assertEquals(app.getString(R.string.notification_short_stale), staleLive.shortCriticalText)
        val staleBar = requireNotNull(activeKeepAlive())
        val staleBarRoot = requireNotNull(staleBar.contentView).apply(app, FrameLayout(app))
        assertEquals(
            app.getString(R.string.notification_short_stale),
            staleBarRoot.findViewById<TextView>(R.id.ka_capsule).text.toString(),
        )

        // 3. Partial cold-start snapshot (missing tasks/state feeds -> canWithdrawPrimary=false)
        //    must keep the redacted stale carrier alive rather than dropping id=1.
        val partialEmpty = Dashboard(pendingFetchedAt = now)
        notifications.render(partialEmpty, scope, keepAliveRunning = true, offline = false)
        assertNotNull(activeLive())
        assertEquals(
            app.getString(R.string.notification_stale_title),
            activeLive()?.extras?.getCharSequence(Notification.EXTRA_TITLE)?.toString(),
        )

        // 4. Authoritative resync confirming all feeds are empty cleanly withdraws id=1.
        val authoritativeEmpty = Dashboard(
            pendingFetchedAt = now.plusSeconds(10),
            stateFetchedAt = now.plusSeconds(10),
            tasksFetchedAt = now.plusSeconds(10),
        )
        now = now.plusSeconds(10)
        notifications.render(authoritativeEmpty, scope, keepAliveRunning = true, offline = false)
        assertNull(activeLive())
    }

    @Test
    fun enablingPromotionRepostsIdenticalLiveTaskWithPromotedExtra() {
        var promotionAllowed = false
        val notifications = LiveNotifications(
            context = app,
            nowProvider = { start },
            superxIsland = inactiveSuperX(),
            canPromoteProvider = { promotionAllowed },
            scheduleFreshness = { _, _, _ -> },
            clearFreshness = {},
        )
        val snapshot = Dashboard(
            tasks = listOf(
                TaskItem("tasks/a.md", title = "背景任务", summary = "执行检查", status = "work", updatedAt = start),
            ),
            openTaskCount = 1,
            pendingFetchedAt = start,
            stateFetchedAt = start,
            tasksFetchedAt = start,
        )

        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        val initial = requireNotNull(activeLive())
        assertFalse(initial.extras.getBoolean("android.requestPromotedOngoing", false))

        // Same task, same counts, same fetchedAt — only promotion eligibility flipped.
        promotionAllowed = true
        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        val promoted = requireNotNull(activeLive())
        assertTrue(promoted.extras.getBoolean("android.requestPromotedOngoing", false))
        assertEquals(app.getString(R.string.ka_capsule_running, 1), promoted.shortCriticalText)
    }

    @Test
    fun unchangedEligibilityDoesNotCancelOrRepostOnRepeatedRenders() {
        val notifications = LiveNotifications(
            context = app,
            nowProvider = { start },
            superxIsland = inactiveSuperX(),
            canPromoteProvider = { true },
            focusAllowedProvider = { true },
            scheduleFreshness = { _, _, _ -> },
            clearFreshness = {},
        )
        val snapshot = Dashboard(
            tasks = listOf(
                TaskItem("tasks/a.md", title = "背景任务", summary = "执行检查", status = "work", updatedAt = start),
            ),
            openTaskCount = 1,
            pendingFetchedAt = start,
            stateFetchedAt = start,
            tasksFetchedAt = start,
            completedFetchedAt = start,
        )

        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        val firstPosted = requireNotNull(activeLive())
        firstPosted.flags = firstPosted.flags or Notification.FLAG_PROMOTED_ONGOING

        // Repeated foreground resumes with unchanged task and unchanged promotion/focus eligibility
        // must not cancel or re-post id=1 (no island flicker, no repeated alert).
        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        assertTrue(activeLive() === firstPosted)
    }

    @Test
    fun xiaomiFocusRecoveryCancelsAndSilentlyRepostsOnlyWhenEligibilityRecovers() {
        var focusAllowed: Boolean? = true
        val notifications = LiveNotifications(
            context = app,
            nowProvider = { start },
            superxIsland = inactiveSuperX(),
            canPromoteProvider = { true },
            focusAllowedProvider = { focusAllowed },
            scheduleFreshness = { _, _, _ -> },
            clearFreshness = {},
        )
        val snapshot = Dashboard(
            tasks = listOf(
                TaskItem("tasks/a.md", title = "背景任务", summary = "执行检查", status = "work", updatedAt = start),
            ),
            openTaskCount = 1,
            pendingFetchedAt = start,
            stateFetchedAt = start,
            tasksFetchedAt = start,
            completedFetchedAt = start,
        )

        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        val initial = requireNotNull(activeLive())

        // Case 1: Focus Notifications toggled OFF then ON.
        focusAllowed = false
        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        focusAllowed = true
        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        val afterToggle = requireNotNull(activeLive())
        assertTrue(afterToggle !== initial)
        assertTrue(afterToggle.extras.getBoolean("android.requestPromotedOngoing", false))
        assertEquals(Notification.GROUP_ALERT_SUMMARY, afterToggle.groupAlertBehavior)
        assertEquals(0, afterToggle.flags and Notification.FLAG_GROUP_SUMMARY)

        // Case 2: ROM stripped FLAG_PROMOTED_ONGOING while user toggled Focus entirely in Settings.
        afterToggle.flags = afterToggle.flags or Notification.FLAG_PROMOTED_ONGOING
        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        assertTrue("unchanged promoted record stays untouched", activeLive() === afterToggle)

        afterToggle.flags = afterToggle.flags and Notification.FLAG_PROMOTED_ONGOING.inv()
        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        val afterStrip = requireNotNull(activeLive())
        assertTrue("lost observed promotion triggers one silent recovery repost", afterStrip !== afterToggle)

        // Next render without regaining the flag does not loop.
        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        assertTrue(activeLive() === afterStrip)
    }

    @Test
    fun xiaomiFocusRecoveryDetectsDroppedIslandKeyWithoutIntermediateRender() {
        var focusKeys: Set<String> = emptySet()
        val notifications = LiveNotifications(
            context = app,
            nowProvider = { start },
            superxIsland = inactiveSuperX(),
            canPromoteProvider = { true },
            focusAllowedProvider = { true },
            focusKeysProvider = { focusKeys },
            scheduleFreshness = { _, _, _ -> },
            clearFreshness = {},
        )
        val snapshot = Dashboard(
            tasks = listOf(
                TaskItem("tasks/a.md", title = "背景任务", summary = "执行检查", status = "work", updatedAt = start),
            ),
            openTaskCount = 1,
            pendingFetchedAt = start,
            stateFetchedAt = start,
            tasksFetchedAt = start,
            completedFetchedAt = start,
        )

        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        val liveSbn = requireNotNull(
            manager.activeNotifications.firstOrNull { it.tag == "collie-live/$scope" && it.id == 1 },
        )
        liveSbn.notification.flags = liveSbn.notification.flags or Notification.FLAG_PROMOTED_ONGOING
        focusKeys = setOf(liveSbn.key)

        // Normal foreground resume while key is present in HyperOS focus_notifs: no-op.
        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        assertTrue(activeLive() === liveSbn.notification)

        // Focus toggled OFF then ON in Settings with ZERO renders while OFF (quiet Hub / keep-alive
        // off): focusAllowed is still true and FLAG_PROMOTED_ONGOING unchanged, only focus_notifs
        // dropped the key. Next foreground resume must cancel and silently repost once.
        focusKeys = emptySet()
        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        val recovered = requireNotNull(activeLive())
        assertTrue("dropped focus_notifs key must trigger recovery repost", recovered !== liveSbn.notification)
        assertEquals("collie-live:$scope", recovered.group)
        assertEquals(Notification.GROUP_ALERT_SUMMARY, recovered.groupAlertBehavior)
        assertEquals(0, recovered.flags and Notification.FLAG_GROUP_SUMMARY)

        // One-shot guard prevents repost looping if focus_notifs stays empty.
        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        assertTrue(activeLive() === recovered)

        // Once HyperOS re-ingests the reposted key into focus_notifs, the guard resets so a later
        // OFF -> ON toggle recovers again.
        val recoveredSbn = requireNotNull(
            manager.activeNotifications.firstOrNull { it.tag == "collie-live/$scope" && it.id == 1 },
        )
        focusKeys = setOf(recoveredSbn.key)
        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        assertTrue(activeLive() === recovered)

        focusKeys = emptySet()
        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        assertTrue("second OFF->ON cycle must recover again", activeLive() !== recovered)
    }

    @Test
    fun queryXiaomiFocusKeysParsesHyperOsSecureSetting() {
        assertNull(queryXiaomiFocusKeys(app))
        Settings.System.putInt(app.contentResolver, "notification_focus_protocol", 3)
        Settings.Secure.putString(
            app.contentResolver,
            "focus_notifs",
            """["0|io.github.taosama.collie.dev|1|collie-live\/abc|10393"]""",
        )
        assertEquals(
            setOf("0|io.github.taosama.collie.dev|1|collie-live/abc|10393"),
            queryXiaomiFocusKeys(app),
        )
    }

    @Test
    fun keepAliveBarIsOnlyPostedWhileForegroundServiceIsRunning() {
        val notifications = LiveNotifications(
            context = app,
            nowProvider = { start },
            superxIsland = inactiveSuperX(),
            canPromoteProvider = { false },
            scheduleFreshness = { _, _, _ -> },
            clearFreshness = {},
        )
        val snapshot = Dashboard(
            openTaskCount = 2,
            pendingFetchedAt = start,
            stateFetchedAt = start,
            tasksFetchedAt = start,
            completedFetchedAt = start,
        )

        // Background FGS start rejected -> keepAliveRunning=false -> no fake id=2 bar.
        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        assertNull(activeKeepAlive())

        // Service enters foreground -> id=2 bar is posted.
        notifications.render(snapshot, scope, keepAliveRunning = true, offline = false)
        assertNotNull(activeKeepAlive())

        // Service stops or fails -> id=2 bar is cancelled.
        notifications.render(snapshot, scope, keepAliveRunning = false, offline = false)
        assertNull(activeKeepAlive())

        // Offline while FGS is running -> id=2 capsule flips to "待同步".
        notifications.render(snapshot, scope, keepAliveRunning = true, offline = true)
        val offlineBar = requireNotNull(activeKeepAlive())
        val root = requireNotNull(offlineBar.contentView).apply(app, FrameLayout(app))
        assertEquals(
            app.getString(R.string.notification_short_stale),
            root.findViewById<TextView>(R.id.ka_capsule).text.toString(),
        )
    }

    @Test
    fun nextChangeDeadlineTracksKeepAliveFreshnessWhenNoPrimaryNoticeExists() {
        val notifications = LiveNotifications(
            context = app,
            nowProvider = { start },
            superxIsland = inactiveSuperX(),
            canPromoteProvider = { false },
            scheduleFreshness = { _, _, _ -> },
            clearFreshness = {},
        )
        val emptyFresh = Dashboard(
            pendingFetchedAt = start,
            stateFetchedAt = start.minus(Duration.ofMinutes(5)),
            tasksFetchedAt = start,
            completedFetchedAt = start.minus(Duration.ofMinutes(7)),
        )

        val next = notifications.render(emptyFresh, scope, keepAliveRunning = true, offline = false)
        assertEquals(start.minus(Duration.ofMinutes(7)).plus(noticeFreshness), next)
    }

    @Test
    fun missingOrStaleCompletedFeedMarksKeepAliveBarStaleWhileKeepingFreshIslandCapsule() {
        val notifications = LiveNotifications(
            context = app,
            nowProvider = { start },
            superxIsland = inactiveSuperX(),
            canPromoteProvider = { true },
            scheduleFreshness = { _, _, _ -> },
            clearFreshness = {},
        )
        val missingCompleted = Dashboard(
            pending = listOf(PendingDecision("e42", summary = "确认发版", at = start, check = true)),
            pendingFetchedAt = start,
            stateFetchedAt = start,
            tasksFetchedAt = start,
            completedFetchedAt = null,
        )

        notifications.render(missingCompleted, scope, keepAliveRunning = true, offline = false)
        val barRoot = requireNotNull(activeKeepAlive()?.contentView).apply(app, FrameLayout(app))
        assertEquals(
            app.getString(R.string.notification_short_stale),
            barRoot.findViewById<TextView>(R.id.ka_capsule).text.toString(),
        )
        assertEquals(
            app.getString(R.string.ka_capsule_pending, 1),
            requireNotNull(activeLive()).shortCriticalText,
        )

        val staleCompleted = missingCompleted.copy(
            completedFetchedAt = start.minus(noticeFreshness).minusSeconds(1),
        )
        notifications.render(staleCompleted, scope, keepAliveRunning = true, offline = false)
        val staleBarRoot = requireNotNull(activeKeepAlive()?.contentView).apply(app, FrameLayout(app))
        assertEquals(
            app.getString(R.string.notification_short_stale),
            staleBarRoot.findViewById<TextView>(R.id.ka_capsule).text.toString(),
        )
    }

    @Test
    fun staleStateFeedMarksBothKeepAliveAndIslandCapsulesStaleEvenWithFreshDecision() {
        val superxPosts = mutableListOf<Notification>()
        val superx = VivoSuperXNotifier(
            context = app,
            supportProbe = { true },
            sceneRegistrar = { _, _ -> true },
            cardPoster = { _, n -> superxPosts += n },
        )
        val staleStateSnapshot = Dashboard(
            pending = listOf(PendingDecision("e42", summary = "确认发版", at = start, check = true)),
            pendingFetchedAt = start,
            stateFetchedAt = start.minus(noticeFreshness).minusSeconds(1),
            tasksFetchedAt = start,
            completedFetchedAt = start,
        )

        // Standard promoted path
        val standard = LiveNotifications(
            context = app,
            nowProvider = { start },
            superxIsland = inactiveSuperX(),
            canPromoteProvider = { true },
            scheduleFreshness = { _, _, _ -> },
            clearFreshness = {},
        )
        standard.render(staleStateSnapshot, scope, keepAliveRunning = true, offline = false)
        val barRoot = requireNotNull(activeKeepAlive()?.contentView).apply(app, FrameLayout(app))
        assertEquals(
            app.getString(R.string.notification_short_stale),
            barRoot.findViewById<TextView>(R.id.ka_capsule).text.toString(),
        )
        assertEquals(
            app.getString(R.string.notification_short_stale),
            requireNotNull(activeLive()).shortCriticalText,
        )

        // SuperX path
        val vivo = LiveNotifications(
            context = app,
            nowProvider = { start },
            superxIsland = superx,
            canPromoteProvider = { false },
            scheduleFreshness = { _, _, _ -> },
            clearFreshness = {},
        )
        vivo.render(staleStateSnapshot, scope, keepAliveRunning = true, offline = false)
        assertEquals(1, superxPosts.size)
        val superxCapsule = requireNotNull(superxPosts.single().extras.getBundle(VivoSuperX.PREFIX + "capsule"))
        assertEquals(
            app.getString(R.string.notification_short_stale),
            superxCapsule.getString(VivoSuperX.PREFIX + "capsule.content"),
        )
    }
}
