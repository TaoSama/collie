package io.github.taosama.collie.notification

import android.app.Application
import android.view.View
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.TextView
import io.github.taosama.collie.R
import io.github.taosama.collie.data.CompanionStatusCounts
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

/**
 * Inflates the id-2 keep-alive card through the real RemoteViews path and locks the
 * four-counter binding.
 *
 * Compilation and plain JVM tests cannot catch a widget outside the RemoteViews
 * allowlist: the layout compiles and an ordinary LayoutInflater accepts a bare
 * `android.view.View`, but on device SystemUI's NotifContentInflater rejects it with
 * `InflateException: Class not allowed to be inflated android.view.View`; a failed
 * foreground-service notification inflation then crashes the host app with
 * `BadForegroundServiceNotificationException` and AMS restarts the service in a loop.
 * The keep-alive divider once was exactly such a bare View (Xiaomi unit, C package).
 * The lint `RemoteViewLayout` check is the static gate; this test is the runtime gate
 * that also proves every bound id survives inflation.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], application = Application::class)
class KeepAliveNotificationViewsTest {

    private val context get() = RuntimeEnvironment.getApplication()

    @Test
    fun keepaliveCardInflatesAndBindsAllFourCountsAndCapsule() {
        val counts = CompanionStatusCounts(
            pendingConfirm = 3,
            awaitingReply = 2,
            inProgress = 5,
            completedToday = 7,
            onlineComputers = 7,
            totalComputers = 7,
        )

        val notification = KeepAliveNotificationViews.build(context, counts)
        val views = requireNotNull(notification.contentView ?: notification.bigContentView) {
            "keep-alive notification must carry the custom RemoteViews content view"
        }
        assertEquals(R.layout.ka_keepalive_counts, views.layoutId)

        // Real RemoteViews inflation + action replay. An allowlist violation throws here,
        // matching the SystemUI inflation failure on device.
        val root = views.apply(context, FrameLayout(context))

        assertEquals(R.id.ka_root, root.id)
        assertEquals("3", root.findViewById<TextView>(R.id.ka_pending_count).text)
        assertEquals("2", root.findViewById<TextView>(R.id.ka_reply_count).text)
        assertEquals("5", root.findViewById<TextView>(R.id.ka_running_count).text)
        assertEquals("7", root.findViewById<TextView>(R.id.ka_done_count).text)

        assertEquals(
            context.getString(R.string.ka_capsule_pending, 3),
            root.findViewById<TextView>(R.id.ka_capsule).text.toString(),
        )
        assertEquals(
            context.getString(R.string.ka_cell_pending),
            root.findViewById<TextView>(R.id.ka_pending_label).text,
        )
        assertEquals(
            context.getString(R.string.ka_cell_reply),
            root.findViewById<TextView>(R.id.ka_reply_label).text,
        )
        assertEquals(
            context.getString(R.string.ka_cell_running),
            root.findViewById<TextView>(R.id.ka_running_label).text,
        )
        assertEquals(
            context.getString(R.string.ka_cell_done),
            root.findViewById<TextView>(R.id.ka_done_label).text,
        )
    }

    @Test
    fun allZeroCountsInflateWithZeroCellsAndIdleCapsule() {
        val counts = CompanionStatusCounts(
            pendingConfirm = 0,
            awaitingReply = 0,
            inProgress = 0,
            completedToday = 0,
            onlineComputers = 7,
            totalComputers = 7,
        )

        val notification = KeepAliveNotificationViews.build(context, counts)
        val root = requireNotNull(notification.contentView ?: notification.bigContentView)
            .apply(context, FrameLayout(context))

        assertEquals("0", root.findViewById<TextView>(R.id.ka_pending_count).text)
        assertEquals("0", root.findViewById<TextView>(R.id.ka_reply_count).text)
        assertEquals("0", root.findViewById<TextView>(R.id.ka_running_count).text)
        assertEquals("0", root.findViewById<TextView>(R.id.ka_done_count).text)
        assertEquals(
            context.getString(R.string.ka_capsule_idle),
            root.findViewById<TextView>(R.id.ka_capsule).text.toString(),
        )
    }

    @Test
    fun countsAbove99CompactTo99Plus() {
        val counts = CompanionStatusCounts(
            pendingConfirm = 120,
            awaitingReply = 0,
            inProgress = 0,
            completedToday = 0,
            onlineComputers = 7,
            totalComputers = 7,
        )

        val notification = KeepAliveNotificationViews.build(context, counts)
        val root = requireNotNull(notification.contentView ?: notification.bigContentView)
            .apply(context, FrameLayout(context))

        assertEquals("99+", root.findViewById<TextView>(R.id.ka_pending_count).text)
        assertEquals(
            context.getString(R.string.ka_capsule_pending, 120),
            root.findViewById<TextView>(R.id.ka_capsule).text.toString(),
        )
    }

    /**
     * Inflation alone does not prove the four labels survive a real layout pass. On the
     * Xiaomi/HyperOS unit (Android 17, density 3.0) the shipped ka layout's label nodes were
     * present in the accessibility tree with the correct text and measured width (99px for three
     * 11sp glyphs) but laid out at zero height — `AccessibilityNodeInfoDumper` logged them as
     * `visible=false` with `boundsInParent Rect(0,0-99,0)`, so uiautomator omitted them and the
     * screenshot showed only the counts. Measure and lay the card out with a realistic width so
     * the count-above-label column contract stays gated; the on-device zero-height collapse needs
     * a structural follow-up (explicit label height or a single two-line cell) verified on unit.
     */
    @Test
    fun laidOutCardGivesEveryLabelPositiveHeightBelowItsCount() {
        val counts = CompanionStatusCounts(3, 2, 5, 7, 7, 7)
        val notification = KeepAliveNotificationViews.build(context, counts)
        val root = requireNotNull(notification.contentView ?: notification.bigContentView)
            .apply(context, FrameLayout(context)) as LinearLayout

        val widthSpec = View.MeasureSpec.makeMeasureSpec(
            context.resources.displayMetrics.widthPixels,
            View.MeasureSpec.EXACTLY,
        )
        val heightSpec = View.MeasureSpec.makeMeasureSpec(4000, View.MeasureSpec.AT_MOST)
        root.measure(widthSpec, heightSpec)
        root.layout(0, 0, root.measuredWidth, root.measuredHeight)

        val pairs = listOf(
            R.id.ka_pending_count to R.id.ka_pending_label,
            R.id.ka_reply_count to R.id.ka_reply_label,
            R.id.ka_running_count to R.id.ka_running_label,
            R.id.ka_done_count to R.id.ka_done_label,
        )
        pairs.forEach { (countId, labelId) ->
            val count = root.findViewById<TextView>(countId)
            val label = root.findViewById<TextView>(labelId)
            assertEquals("label $labelId must be visible", View.VISIBLE, label.visibility)
            assertTrue("label $labelId measuredHeight=${label.measuredHeight}", label.measuredHeight > 0)
            assertTrue("label $labelId laid-out height=${label.height}", label.height > 0)
            assertTrue(
                "label $labelId top=${label.top} must sit below count bottom=${count.bottom}",
                label.top >= count.bottom,
            )
            assertTrue(
                "label $labelId bottom=${label.bottom} must stay inside root height=${root.height}",
                label.bottom <= root.height,
            )
        }
    }
}
