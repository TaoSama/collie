package io.github.taosama.collie.notification

import android.app.Application
import android.app.Notification
import io.github.taosama.collie.R
import io.github.taosama.collie.ui.Routes
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import java.time.Instant

/**
 * Locks the Xiaomi-island carrier contract: notification id 1 (`collie-live/<scope>`) must be a
 * system ProgressStyle record with the unified white wolf vector small icon and no app-custom
 * RemoteViews content view — a custom card is what makes AOSP withhold FLAG_PROMOTED_ONGOING and
 * HyperOS drop the focus/island capsule. The black card visuals live on the id-2 bar and the
 * decision cards, covered by their own tests and on-device verification.
 *
 * The expanded card's second line (`Notification.EXTRA_TEXT`) is the task subtitle truncated to one
 * line, never the global four-counter capsule; the capsule only feeds `shortCriticalText` for the
 * collapsed island pill and the lock-screen public version.
 *
 * The `Notification.style` field and the `isColorized()` reader are hidden from the public SDK
 * jar even though the Builder setters are public, so the style/color contract is read through
 * reflection against the Robolectric framework class.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], application = Application::class)
class StandardLiveNotificationTest {

    private val context get() = RuntimeEnvironment.getApplication()
    private val scope = "a".repeat(64)
    private val now = Instant.parse("2026-12-06T01:40:00Z")

    @Test
    fun buildUsesStandardProgressTemplateUnifiedIconAndSystemContentView() {
        val notice = Notice(
            key = "leader:run-1",
            kind = NoticeKind.Workflow,
            route = Routes.home(),
            fetchedAt = now,
            updatedAt = now,
            title = "修复上下文窗口识别",
            summary = "分段进度",
            progress = MeasuredProgress(
                completed = 2,
                total = 5,
                segments = listOf(2, 3),
                failed = 0,
                unit = ProgressUnit.WorkItems,
            ),
        )

        val notification = StandardLiveNotification.build(context, notice, scope, "2进行中")

        assertTrue(
            "carrier must use the system ProgressStyle template",
            notification.isFrameworkStyle(Notification.ProgressStyle::class.java),
        )
        assertEquals(Notification.CATEGORY_PROGRESS, notification.category)
        assertTrue(notification.flags and Notification.FLAG_ONGOING_EVENT != 0)
        assertFalse(
            "promotion eligibility requires colorized=false",
            notification.isFrameworkColorized(),
        )
        assertEquals(
            "the status-bar icon must be the unified white wolf vector, not a state bitmap",
            R.drawable.ic_collie_notification,
            notification.smallIcon?.resId,
        )
        assertEquals(
            "expanded second line must be the task subtitle, not the count capsule",
            "分段进度",
            notification.extras.getCharSequence(Notification.EXTRA_TEXT)?.toString(),
        )
        // The capsule is still passed to setShortCriticalText for the collapsed island pill;
        // that promotion branch requires a created LOW channel plus canPostPromotedNotifications
        // and is covered by on-device island evidence rather than this plain Robolectric setup.
        assertSystemTemplateContentView(notification)
    }

    @Test
    fun buildWithoutProgressUsesIndeterminateStyleAndStillBuilds() {
        val notice = Notice(
            key = "task:tasks/a.md",
            kind = NoticeKind.Running,
            route = Routes.home(),
            fetchedAt = now,
            updatedAt = null,
            title = "整理上下文",
            summary = "",
            count = 2,
        )

        val notification = StandardLiveNotification.build(context, notice, scope, "2进行中")

        assertTrue(notification.isFrameworkStyle(Notification.ProgressStyle::class.java))
        assertEquals(now.toEpochMilli(), notification.`when`)
        assertEquals(
            "empty summary falls back to the generic running copy",
            context.getString(R.string.notification_running),
            notification.extras.getCharSequence(Notification.EXTRA_TEXT)?.toString(),
        )
        assertSystemTemplateContentView(notification)
    }

    @Test
    fun expandedSecondLineUsesTruncatedSubtitleInsteadOfCapsule() {
        val longSummary = "副标题".repeat(30) + "尾部标记"
        val notice = Notice(
            key = "leader:run-2",
            kind = NoticeKind.Running,
            route = Routes.home(),
            fetchedAt = now,
            updatedAt = now,
            title = "话题+类 OKR 目标",
            summary = longSummary,
        )

        val notification = StandardLiveNotification.build(context, notice, scope, "7进行中")
        val secondLine = notification.extras
            .getCharSequence(Notification.EXTRA_TEXT)?.toString().orEmpty()

        assertNotEquals("the count capsule must not be the expanded second line", "7进行中", secondLine)
        assertTrue(
            "subtitle must be truncated to the compact budget (48 code points): $secondLine",
            secondLine.codePointCount(0, secondLine.length) <= 48,
        )
        assertTrue("truncated subtitle must end with an ellipsis: $secondLine", secondLine.endsWith("…"))
        assertEquals(notice.islandSubtitle().resolve(context), secondLine)
    }

    /**
     * The carrier may carry the system-generated template RemoteViews, but never one of this
     * app's custom card layouts — those belong to the id-2 four-counter bar and the decision
     * cards under their own tags.
     */
    private fun assertSystemTemplateContentView(notification: Notification) {
        val contentView = notification.contentView ?: return
        assertTrue(
            "custom app layout ${contentView.layoutId} leaked into the island carrier",
            contentView.layoutId !in APP_CUSTOM_NOTIFICATION_LAYOUTS,
        )
    }

    private fun Notification.isFrameworkStyle(styleClass: Class<out Notification.Style>): Boolean =
        Notification::class.java
            .getMethod("isStyle", Class::class.java)
            .invoke(this, styleClass) as Boolean

    private fun Notification.isFrameworkColorized(): Boolean =
        Notification::class.java.getMethod("isColorized").invoke(this) as Boolean

    private companion object {
        val APP_CUSTOM_NOTIFICATION_LAYOUTS = setOf(
            R.layout.ka_keepalive_counts,
            R.layout.notification_decision,
        )
    }
}
