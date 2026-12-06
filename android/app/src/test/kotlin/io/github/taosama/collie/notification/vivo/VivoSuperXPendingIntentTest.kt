package io.github.taosama.collie.notification.vivo

import android.app.Application
import io.github.taosama.collie.notification.actionKey
import io.github.taosama.collie.sync.DecisionAction
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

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
    fun sameSlotKeepsItsOriginalDecisionAndSeparatesEveryIdentityField() {
        val action = DecisionAction("e1", "原选项")
        val first = superXDecisionPendingIntent(context, scope, action, 0)
        assertEquals(first, superXDecisionPendingIntent(context, scope, action, 0))

        val changes = listOf(
            scope to action.copy(id = "e2"),
            scope to action.copy(choice = "新选项"),
            "b".repeat(64) to action,
        )
        for ((changedScope, changedAction) in changes) {
            val next = superXDecisionPendingIntent(context, changedScope, changedAction, 0)
            assertNotEquals(first, next)
            val intent = shadowOf(next).savedIntent
            assertEquals(changedScope, intent.getStringExtra(SuperXDecisionReceiver.EXTRA_SCOPE))
            assertEquals(changedAction.id, intent.getStringExtra(SuperXDecisionReceiver.EXTRA_DECISION_ID))
            assertEquals(changedAction.choice, intent.getStringExtra(SuperXDecisionReceiver.EXTRA_CHOICE))
        }
        val original = shadowOf(first).savedIntent
        assertEquals(scope, original.getStringExtra(SuperXDecisionReceiver.EXTRA_SCOPE))
        assertEquals(action.id, original.getStringExtra(SuperXDecisionReceiver.EXTRA_DECISION_ID))
        assertEquals(action.choice, original.getStringExtra(SuperXDecisionReceiver.EXTRA_CHOICE))
    }
}
