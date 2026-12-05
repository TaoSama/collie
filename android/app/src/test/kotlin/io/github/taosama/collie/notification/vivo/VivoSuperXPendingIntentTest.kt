package io.github.taosama.collie.notification.vivo

import android.app.Application
import android.app.PendingIntent
import io.github.taosama.collie.notification.actionKey
import io.github.taosama.collie.sync.DecisionAction
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

/**
 * Locks the PendingIntent identity contract behind the SuperX button row:
 * per-slot request codes, broadcast destination, immutable + UPDATE_CURRENT flags, and the
 * decision identity extras that [SuperXDecisionReceiver] validates. The cross-card record reuse
 * itself is an AMS behaviour covered on-device; here we pin the flags that make refresh correct.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], manifest = Config.NONE, application = Application::class)
class VivoSuperXPendingIntentTest {

    private val scope = "a".repeat(64)
    private val context get() = RuntimeEnvironment.getApplication()

    @Test
    fun eachSlotGetsItsOwnRequestCodeAndReceiverTarget() {
        val action = DecisionAction("e12")

        listOf(0, 1, 2).forEach { index ->
            val pendingIntent = superXDecisionPendingIntent(context, scope, action, index)
            val shadow = shadowOf(pendingIntent)

            assertEquals(VivoSuperX.BUTTON_REQUEST_BASE + index, shadow.requestCode)
            assertTrue("slot $index must be a broadcast", shadow.isBroadcast)
            assertTrue("slot $index must be immutable", shadow.isImmutable)
            assertTrue(
                "slot $index must refresh reused extras via UPDATE_CURRENT",
                shadow.flags and PendingIntent.FLAG_UPDATE_CURRENT != 0,
            )

            val intent = shadow.savedIntent
            assertEquals(
                SuperXDecisionReceiver::class.java.name,
                intent.component?.className,
            )
            assertEquals(SuperXDecisionReceiver.ACTION_SUPERX_DECISION, intent.action)
            assertEquals(scope, intent.getStringExtra(SuperXDecisionReceiver.EXTRA_SCOPE))
            assertEquals("e12", intent.getStringExtra(SuperXDecisionReceiver.EXTRA_DECISION_ID))
            assertEquals(
                action.actionKey(),
                intent.getStringExtra(SuperXDecisionReceiver.EXTRA_ACTION_KEY),
            )
            assertNull(intent.getStringExtra(SuperXDecisionReceiver.EXTRA_CHOICE))
        }
    }

    @Test
    fun choiceButtonCarriesTheChoiceAndItsDigestKey() {
        val approve = DecisionAction("e13", "同意")

        val shadow = shadowOf(superXDecisionPendingIntent(context, scope, approve, 1))

        assertEquals(VivoSuperX.BUTTON_REQUEST_BASE + 1, shadow.requestCode)
        val intent = shadow.savedIntent
        assertEquals("同意", intent.getStringExtra(SuperXDecisionReceiver.EXTRA_CHOICE))
        assertEquals(
            approve.actionKey(),
            intent.getStringExtra(SuperXDecisionReceiver.EXTRA_ACTION_KEY),
        )
    }

    @Test
    fun sameSlotAcrossCardsRefreshesTheReusedSlotRecord() {
        // The system reuses one PendingIntent record per (request code, filterEquals identity),
        // and Intent.filterEquals ignores extras, so slot 0's record is shared across decision
        // cards. Every card must still pass FLAG_UPDATE_CURRENT and bind its own identity extras;
        // the latest card's extras are then what the reused record delivers. The first binding is
        // asserted before the second build because Robolectric models record reuse and refreshes
        // the shared shadow on the second build, mirroring the AMS behaviour locked end to end on
        // the device.
        val first = superXDecisionPendingIntent(context, scope, DecisionAction("e1"), 0)
        val firstShadow = shadowOf(first)
        assertEquals(VivoSuperX.BUTTON_REQUEST_BASE, firstShadow.requestCode)
        assertTrue(firstShadow.flags and PendingIntent.FLAG_UPDATE_CURRENT != 0)
        assertEquals(
            "e1",
            firstShadow.savedIntent.getStringExtra(SuperXDecisionReceiver.EXTRA_DECISION_ID),
        )

        val latestAction = DecisionAction("e2", "拒绝")
        val second = superXDecisionPendingIntent(context, scope, latestAction, 0)
        val secondShadow = shadowOf(second)
        assertEquals(VivoSuperX.BUTTON_REQUEST_BASE, secondShadow.requestCode)
        assertTrue(secondShadow.flags and PendingIntent.FLAG_UPDATE_CURRENT != 0)
        assertEquals(
            "e2",
            secondShadow.savedIntent.getStringExtra(SuperXDecisionReceiver.EXTRA_DECISION_ID),
        )
        assertEquals(
            "拒绝",
            secondShadow.savedIntent.getStringExtra(SuperXDecisionReceiver.EXTRA_CHOICE),
        )
        assertEquals(
            latestAction.actionKey(),
            secondShadow.savedIntent.getStringExtra(SuperXDecisionReceiver.EXTRA_ACTION_KEY),
        )
    }
}
