package io.github.taosama.collie.notification

import android.app.Application
import android.app.Notification
import io.github.taosama.collie.R
import io.github.taosama.collie.data.CompanionStatusCounts
import io.github.taosama.collie.data.ProjectItem
import io.github.taosama.collie.data.TaskItem
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import java.time.Instant

/**
 * Locks the Direction B pure-native id=2 keep-alive notification:
 * - Zero custom RemoteViews (`contentView == null`, `bigContentView == null`);
 * - Title fixed to `Collie 正在后台同步` across every state;
 * - Compact single-line when an island is active vs full native [Notification.InboxStyle] with
 *   `打开 Collie` + `看最新任务` when falling back / handed off;
 * - Xiaomi omits `largeIcon` (fixed App icon per `#t23425`), vivo sets `ic_collie`.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], application = Application::class)
class KeepAliveNotificationViewsTest {

    private val context get() = RuntimeEnvironment.getApplication()
    private val scope = "k".repeat(64)
    private val t0 = Instant.parse("2026-12-06T03:46:00Z")

    private fun sampleSummary(): TaskGroupSummary {
        val collie = ProjectItem("p-collie", "collie")
        val other = ProjectItem("p-other", "other")
        val tasks = listOf(
            TaskItem("tasks/a.md", title = "android-keepalive-island", projects = listOf(collie, other), updatedAt = t0),
            TaskItem("tasks/b.md", title = "devbox-android-env", projects = listOf(collie), updatedAt = t0.minusSeconds(480)),
            TaskItem("tasks/c.md", title = "cleanup-test-threads", projects = listOf(collie), updatedAt = t0.minusSeconds(1560)),
        )
        return summarizeTaskGroups(tasks, openTaskCount = 9)
    }

    @Test
    fun compactNativeKeepAliveUsesFixedTitleLabelFirstCountsAndNoRemoteViews() {
        val counts = CompanionStatusCounts(0, 0, 9, 4, 7, 7)
        val notification = KeepAliveNotificationViews.build(
            context = context,
            counts = counts,
            groupSummary = sampleSummary(),
            expandedFallback = false,
            scope = scope,
            useLargeBrandIcon = false,
        )

        assertNull("id=2 must be pure native with no custom contentView", notification.contentView)
        assertNull("id=2 must be pure native with no custom bigContentView", notification.bigContentView)
        assertNull("Xiaomi id=2 must omit largeIcon to keep fixed App icon", notification.getLargeIcon())
        assertEquals("Collie 正在后台同步", notification.extras.getCharSequence(Notification.EXTRA_TITLE)?.toString())
        assertEquals(
            "进行中 9（collie 2 · 跨项目 1）· 今日完成 4",
            notification.extras.getCharSequence(Notification.EXTRA_TEXT)?.toString(),
        )
        assertTrue(notification.actions.isNullOrEmpty())
        assertEquals(Notification.VISIBILITY_PRIVATE, notification.visibility)
        assertEquals(
            "运行中",
            notification.publicVersion?.extras?.getCharSequence(Notification.EXTRA_TEXT)?.toString(),
        )
    }

    @Test
    fun fallbackInboxStyleIncludesFourCountsRecentTasksTwoActionsAndVivoBrandIcon() {
        val counts = CompanionStatusCounts(0, 0, 9, 4, 7, 7)
        val notification = KeepAliveNotificationViews.build(
            context = context,
            counts = counts,
            groupSummary = sampleSummary(),
            expandedFallback = true,
            scope = scope,
            useLargeBrandIcon = true,
        )

        assertEquals(R.mipmap.ic_collie, notification.getLargeIcon()?.resId)
        assertEquals("Collie 正在后台同步", notification.extras.getCharSequence(Notification.EXTRA_TITLE)?.toString())
        val lines = notification.extras.getCharSequenceArray(Notification.EXTRA_TEXT_LINES)
            ?.map { it.toString() }.orEmpty()
        assertEquals(4, lines.size)
        assertEquals("待确认 0 · 待回复 0 · 进行中 9 · 今日完成 4", lines[0])
        assertTrue(lines[1].contains("android-keepalive-island"))
        assertEquals(listOf("打开 Collie", "看最新任务"), notification.actions?.map { it.title.toString() })
    }

    @Test
    fun offlineStaleAndIdleKeepFixedTitleAndRedactedPublicVersion() {
        val counts = CompanionStatusCounts(2, 1, 5, 4, 7, 7)
        val offline = KeepAliveNotificationViews.build(context, counts, offline = true, stale = true)
        assertEquals("Collie 正在后台同步", offline.extras.getCharSequence(Notification.EXTRA_TITLE)?.toString())
        assertEquals(
            context.getString(R.string.ka_body_offline),
            offline.extras.getCharSequence(Notification.EXTRA_TEXT)?.toString(),
        )
        assertTrue(offline.actions.isNullOrEmpty())
        assertEquals("等待重连", offline.publicVersion?.extras?.getCharSequence(Notification.EXTRA_TEXT)?.toString())

        val stale = KeepAliveNotificationViews.build(context, counts, offline = false, stale = true)
        assertEquals("Collie 正在后台同步", stale.extras.getCharSequence(Notification.EXTRA_TITLE)?.toString())
        assertEquals(
            context.getString(R.string.ka_body_stale),
            stale.extras.getCharSequence(Notification.EXTRA_TEXT)?.toString(),
        )
        assertEquals("待同步", stale.publicVersion?.extras?.getCharSequence(Notification.EXTRA_TEXT)?.toString())

        val idle = KeepAliveNotificationViews.build(context, CompanionStatusCounts(0, 0, 0, 4, 7, 7))
        assertEquals("Collie 正在后台同步", idle.extras.getCharSequence(Notification.EXTRA_TITLE)?.toString())
        assertEquals("空闲 · 在线 7/7 · 今日完成 4", idle.extras.getCharSequence(Notification.EXTRA_TEXT)?.toString())
        assertEquals("空闲", idle.publicVersion?.extras?.getCharSequence(Notification.EXTRA_TEXT)?.toString())
    }
}
