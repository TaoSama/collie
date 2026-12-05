package io.github.taosama.collie.notification

import android.app.Application
import android.util.TypedValue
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
import kotlin.math.roundToInt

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
        val collapsed = requireNotNull(notification.contentView) {
            "keep-alive notification must carry the compact collapsed RemoteViews"
        }
        val expanded = requireNotNull(notification.bigContentView) {
            "keep-alive notification must carry the expanded RemoteViews"
        }
        assertEquals(R.layout.ka_keepalive_counts_collapsed, collapsed.layoutId)
        assertEquals(R.layout.ka_keepalive_counts, expanded.layoutId)

        // Real RemoteViews inflation + action replay for both collapsed and expanded surfaces.
        listOf(collapsed, expanded).forEach { views ->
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

    @Test
    fun staleKeepAliveBarShowsStaleCapsuleAndContentText() {
        val counts = CompanionStatusCounts(2, 1, 5, 3, 7, 7)
        val notification = KeepAliveNotificationViews.build(context, counts, stale = true)
        val root = requireNotNull(notification.contentView ?: notification.bigContentView)
            .apply(context, FrameLayout(context))

        assertEquals(
            context.getString(R.string.notification_short_stale),
            root.findViewById<TextView>(R.id.ka_capsule).text.toString(),
        )
        assertEquals(
            context.getString(R.string.notification_stale_short_description),
            notification.extras.getCharSequence(android.app.Notification.EXTRA_TEXT)?.toString(),
        )
    }

    /**
     * Inflation alone does not prove the four labels survive a real layout pass. SystemUI caps
     * collapsed `customContentView` cards at ~106dp (318px at density 3.0 on HyperOS): when the
     * card needed ~123dp, the four-column row hit `ka_root`'s bottom padding right below the
     * counts, leaving -3px for the labels (`AccessibilityNodeInfoDumper` logged them as
     * `visible=false` with `boundsInParent Rect(0,0-99,0)`).
     *
     * Gate both the unconstrained natural height (must fit inside 106dp) and a constrained 106dp
     * layout pass with root-relative coordinates, plus explicit positive label height.
     */
    @Test
    fun laidOutCardGivesEveryLabelPositiveHeightBelowItsCount() {
        val counts = CompanionStatusCounts(3, 2, 5, 7, 7, 7)
        val notification = KeepAliveNotificationViews.build(context, counts)
        assertCardGeometry(
            views = requireNotNull(notification.contentView),
            maxHeightDp = 60f,
            minLabelHeightDp = 15f,
        )
        assertCardGeometry(
            views = requireNotNull(notification.bigContentView),
            maxHeightDp = 106f,
            minLabelHeightDp = 18f,
        )
    }

    @Test
    fun collapsedCardGivesEveryThreeCharLabelEnoughWidthInNarrowSlot() {
        // HyperOS renders the app icon and expand chevron outside customContentView inside the
        // collapsed shade slot, leaving ~240dp for the card. Each 3-character CJK label at 10sp
        // needs at least 3em (~30dp) plus horizontal margin to avoid clipping the final glyph.
        listOf(
            CompanionStatusCounts(1, 0, 4, 2, 7, 7),
            CompanionStatusCounts(120, 0, 99, 12, 7, 7),
        ).forEach { counts ->
            val notification = KeepAliveNotificationViews.build(context, counts)
            val root = requireNotNull(notification.contentView).apply(context, FrameLayout(context)) as LinearLayout
            val narrowWidthPx = dpToPx(240f)
            val maxHeightPx = dpToPx(60f)
            root.measure(
                View.MeasureSpec.makeMeasureSpec(narrowWidthPx, View.MeasureSpec.EXACTLY),
                View.MeasureSpec.makeMeasureSpec(maxHeightPx, View.MeasureSpec.AT_MOST),
            )
            root.layout(0, 0, root.measuredWidth, root.measuredHeight)
            assertTrue("collapsed height ${root.height}px exceeds 60dp ($maxHeightPx px)", root.height <= maxHeightPx)
            listOf(
                R.id.ka_pending_label,
                R.id.ka_reply_label,
                R.id.ka_running_label,
                R.id.ka_done_label,
            ).forEach { labelId ->
                val label = root.findViewById<TextView>(labelId)
                val column = label.parent as View
                val requiredCjkWidthPx = kotlin.math.ceil(label.text.length * label.textSize.toDouble()).toInt()
                assertTrue(
                    "column for $labelId width=${column.width}px < required 3-CJK width=${requiredCjkWidthPx}px",
                    column.width >= requiredCjkWidthPx,
                )
            }
        }
    }

    private fun assertCardGeometry(
        views: android.widget.RemoteViews,
        maxHeightDp: Float,
        minLabelHeightDp: Float,
    ) {
        val root = views.apply(context, FrameLayout(context)) as LinearLayout

        val maxHeightPx = dpToPx(maxHeightDp)
        val minLabelHeightPx = dpToPx(minLabelHeightDp)
        val widthSpec = View.MeasureSpec.makeMeasureSpec(
            context.resources.displayMetrics.widthPixels,
            View.MeasureSpec.EXACTLY,
        )

        val naturalHeightSpec = View.MeasureSpec.makeMeasureSpec(4000, View.MeasureSpec.AT_MOST)
        root.measure(widthSpec, naturalHeightSpec)
        assertTrue(
            "card natural height ${root.measuredHeight}px must fit inside ${maxHeightDp}dp ($maxHeightPx px)",
            root.measuredHeight <= maxHeightPx,
        )

        val cappedHeightSpec = View.MeasureSpec.makeMeasureSpec(
            maxHeightPx,
            View.MeasureSpec.AT_MOST,
        )
        root.measure(widthSpec, cappedHeightSpec)
        root.layout(0, 0, root.measuredWidth, root.measuredHeight)

        val contentBottom = root.height - root.paddingBottom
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
            assertTrue(
                "label $labelId measuredHeight=${label.measuredHeight} < $minLabelHeightPx",
                label.measuredHeight >= minLabelHeightPx,
            )
            assertTrue(
                "label $labelId laid-out height=${label.height} < $minLabelHeightPx",
                label.height >= minLabelHeightPx,
            )
            assertTrue(
                "label $labelId top=${label.top} must sit below count bottom=${count.bottom}",
                label.top >= count.bottom,
            )
            val labelBottomInRoot = bottomRelativeTo(label, root)
            assertTrue(
                "label $labelId bottom in root ($labelBottomInRoot) exceeds content bottom ($contentBottom)",
                labelBottomInRoot <= contentBottom,
            )
        }
    }

    private fun dpToPx(dp: Float): Int = TypedValue.applyDimension(
        TypedValue.COMPLEX_UNIT_DIP,
        dp,
        context.resources.displayMetrics,
    ).roundToInt()

    private fun bottomRelativeTo(view: View, ancestor: View): Int {
        var bottom = view.bottom
        var current = view.parent as? View
        while (current != null && current !== ancestor) {
            bottom += current.top
            current = current.parent as? View
        }
        return bottom
    }
}
