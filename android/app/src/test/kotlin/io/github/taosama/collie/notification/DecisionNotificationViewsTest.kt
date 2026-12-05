package io.github.taosama.collie.notification

import android.app.Application
import android.app.PendingIntent
import android.content.Intent
import android.content.res.Configuration
import android.view.View
import android.widget.FrameLayout
import android.widget.TextView
import io.github.taosama.collie.R
import io.github.taosama.collie.data.PendingDecision
import io.github.taosama.collie.ui.Routes
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import java.time.Instant

/**
 * Runtime inflation contract for the collie-pending decision card
 * ([R.layout.notification_decision]). Like [KeepAliveNotificationViewsTest], this
 * replays the RemoteViews actions through a real inflation so an allowlist violation
 * or a bad bound resource fails the unit gate instead of crashing SystemUI inflation
 * on device. Also locks the button-row visibility policy: check-only decisions get
 * one acknowledgement button, three options get three pills, bare decisions hide
 * the row.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], application = Application::class)
class DecisionNotificationViewsTest {

    private val context get() = RuntimeEnvironment.getApplication()
    private val scope = "b".repeat(64)
    private val now = Instant.parse("2026-12-06T02:10:00Z")

    private fun deleteIntent(): PendingIntent = PendingIntent.getBroadcast(
        context,
        7,
        Intent("io.github.taosama.collie.test.DELETE_DECISION"),
        PendingIntent.FLAG_IMMUTABLE,
    )

    private fun notice(pending: PendingDecision? = null, summary: String = "请确认是否合并该改动") = Notice(
        key = "decision:e12",
        kind = NoticeKind.Decision,
        route = Routes.home(),
        fetchedAt = now,
        updatedAt = now,
        title = "需要你确认",
        summary = summary,
        pending = pending,
    )

    private fun inflate(notification: android.app.Notification): View {
        val views = requireNotNull(notification.contentView ?: notification.bigContentView) {
            "decision notification must carry the custom RemoteViews content view"
        }
        assertEquals(R.layout.notification_decision, views.layoutId)
        return views.apply(context, FrameLayout(context))
    }

    @Test
    fun checkOnlyDecisionInflatesWithHeadlineSummaryAndOneAcknowledgeButton() {
        val notification = DecisionNotificationViews.build(
            context,
            notice(PendingDecision("e12", check = true)),
            scope,
            timeoutMillis = null,
            deleteIntent = deleteIntent(),
        )

        val root = inflate(notification)
        assertEquals(R.id.dc_card, root.id)
        assertEquals("需要你确认", root.findViewById<TextView>(R.id.dc_headline).text.toString())
        assertEquals(
            cleanDecisionSummary("请确认是否合并该改动"),
            root.findViewById<TextView>(R.id.dc_summary).text.toString(),
        )

        assertEquals(View.VISIBLE, root.findViewById<View>(R.id.dc_buttons).visibility)
        assertEquals(View.VISIBLE, root.findViewById<View>(R.id.dc_button_0).visibility)
        assertEquals(
            context.getString(R.string.decision_acknowledged),
            root.findViewById<TextView>(R.id.dc_button_0).text.toString(),
        )
        assertEquals(View.GONE, root.findViewById<View>(R.id.dc_button_1).visibility)
        assertEquals(View.GONE, root.findViewById<View>(R.id.dc_button_2).visibility)
    }

    @Test
    fun threeChoiceDecisionInflatesAllThreePills() {
        val notification = DecisionNotificationViews.build(
            context,
            notice(PendingDecision("e13", options = listOf("同意", "稍后", "拒绝"))),
            scope,
            timeoutMillis = 60_000L,
            deleteIntent = deleteIntent(),
        )

        val root = inflate(notification)
        assertEquals(View.VISIBLE, root.findViewById<View>(R.id.dc_buttons).visibility)
        listOf(R.id.dc_button_0, R.id.dc_button_1, R.id.dc_button_2).forEach { id ->
            val button = root.findViewById<TextView>(id)
            assertEquals(View.VISIBLE, button.visibility)
            assertNotNull(button.text)
            assertEquals(true, button.text.isNotBlank())
        }
    }

    @Test
    fun collidingOptionsDisambiguateOrHideDirectSubmitButtons() {
        val disambiguated = inflate(
            DecisionNotificationViews.build(
                context,
                notice(PendingDecision("e14", options = listOf("A：保留（只限本次）", "B：保留（长期）"))),
                scope,
                timeoutMillis = null,
                deleteIntent = deleteIntent(),
            ),
        )
        assertEquals(View.VISIBLE, disambiguated.findViewById<View>(R.id.dc_buttons).visibility)
        assertEquals("A：保留", disambiguated.findViewById<TextView>(R.id.dc_button_0).text.toString())
        assertEquals("B：保留", disambiguated.findViewById<TextView>(R.id.dc_button_1).text.toString())

        val ambiguous = inflate(
            DecisionNotificationViews.build(
                context,
                notice(
                    PendingDecision(
                        "e15",
                        options = listOf("这是一个非常非常长的选项甲", "这是一个非常非常长的选项乙"),
                    ),
                ),
                scope,
                timeoutMillis = null,
                deleteIntent = deleteIntent(),
            ),
        )
        assertEquals(View.GONE, ambiguous.findViewById<View>(R.id.dc_buttons).visibility)

        // Three-button narrow-card ellipsis collision (identical 6-glyph prefix, tail differs).
        val tailDiffThree = inflate(
            DecisionNotificationViews.build(
                context,
                notice(
                    PendingDecision(
                        "e16",
                        options = listOf("保留当前设置仅本", "保留当前设置仅长", "恢复默认设置"),
                    ),
                ),
                scope,
                timeoutMillis = null,
                deleteIntent = deleteIntent(),
            ),
        )
        assertEquals(View.GONE, tailDiffThree.findViewById<View>(R.id.dc_buttons).visibility)
    }

    @Test
    fun narrowScreenWithLargeFontScaleHidesButtonsWhenEllipsisCollides() {
        val narrowConfig = Configuration(context.resources.configuration).apply {
            screenWidthDp = 320
            fontScale = 2.0f
        }
        val narrowContext = context.createConfigurationContext(narrowConfig)
        narrowContext.resources.displayMetrics.apply {
            density = 1f
            scaledDensity = 2.0f
            widthPixels = 320
        }

        // Passes distinctChoiceLabels (3 buttons, differ at code point 3), yet at 320dp width and
        // 2.0x font scale the narrow equal-width slots ellipsize both leading options to "保留…".
        val threeOptions = listOf("保留甲当前选项", "保留乙当前选项", "取消")
        assertEquals(threeOptions, distinctChoiceLabels(threeOptions, "已看"))
        assertFalse(DecisionNotificationViews.visibleButtonLabelsFitDistinctly(narrowContext, threeOptions))

        val notification = DecisionNotificationViews.build(
            narrowContext,
            notice(PendingDecision("e17", options = threeOptions)),
            scope,
            timeoutMillis = null,
            deleteIntent = deleteIntent(),
        )
        val root = inflate(notification)
        assertEquals(View.GONE, root.findViewById<View>(R.id.dc_buttons).visibility)
        assertTrue(DecisionNotificationViews.visibleButtonLabelsFitDistinctly(context, listOf("同意", "稍后", "拒绝")))
    }

    @Test
    fun bareDecisionWithoutActionsHidesButtonRowAndStillInflates() {
        val notification = DecisionNotificationViews.build(
            context,
            notice(pending = null),
            scope,
            timeoutMillis = null,
            deleteIntent = deleteIntent(),
        )

        val root = inflate(notification)
        assertEquals(R.id.dc_card, root.id)
        assertEquals("需要你确认", root.findViewById<TextView>(R.id.dc_headline).text.toString())
        assertEquals(View.GONE, root.findViewById<View>(R.id.dc_buttons).visibility)
    }
}
