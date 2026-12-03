package io.github.taosama.collie.notification

import io.github.taosama.collie.data.PendingDecision
import io.github.taosama.collie.sync.DecisionAction
import io.github.taosama.collie.sync.DecisionResult
import io.github.taosama.collie.sync.nativeChoices
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class DecisionNotificationActionsTest {
    private val scope = "a".repeat(64)

    @Test fun actionIdentityBindsChoiceAndScopesTheWebFallback() {
        val ack = DecisionAction("e12")
        val approve = DecisionAction("e12", "批准")
        val decline = DecisionAction("e12", "稍后再看")
        assertNotEquals(approve.actionKey(), decline.actionKey())
        assertEquals("#/d/e12", ScopedNotificationDecision.from(scope, "e12", ack.actionKey(), null)?.route)
        val request = ScopedNotificationDecision.from(scope, "e12", approve.actionKey(), approve.choice)
        assertEquals(scope, request?.scope)
        assertEquals(approve, request?.action)
        assertNull(ScopedNotificationDecision.from(scope, "e12", approve.actionKey(), decline.choice))
        assertNull(ScopedNotificationDecision.from(scope, "e12", ack.actionKey(), approve.choice))
        assertNull(ScopedNotificationDecision.from("unknown", "e12", ack.actionKey(), null))
        assertNull(ScopedNotificationDecision.from(scope, "e12/../../settings", ack.actionKey(), null))
    }

    @Test fun onlyAcknowledgementsAndOneToThreeOptionsAreEligible() {
        val check = PendingDecision("e12", check = true)
        assertTrue(check.canAcknowledge)
        assertTrue(check.nativeChoices.isEmpty())
        assertFalse(check.copy(requireChoice = true).canAcknowledge)
        val options = listOf("批准", "稍后再看", "退回")
        assertEquals(options, check.copy(options = options).nativeChoices)
        assertTrue(check.copy(options = options + "更多").nativeChoices.isEmpty())
        assertTrue(check.copy(options = listOf("批准", "批准")).nativeChoices.isEmpty())
        assertTrue(PendingDecision("e12").nativeChoices.isEmpty())
    }

    @Test fun failuresOpenTheWebAndConfirmedOrInFlightWritesDoNot() {
        assertFalse(DecisionResult.ACKNOWLEDGED.shouldOpenWeb)
        assertFalse(DecisionResult.CHOSEN.shouldOpenWeb)
        assertFalse(DecisionResult.IN_FLIGHT.shouldOpenWeb)
        assertTrue(DecisionResult.CHANGED.shouldOpenWeb)
        assertTrue(DecisionResult.ALREADY_CLOSED.shouldOpenWeb)
        assertTrue(DecisionResult.UNVERIFIED.shouldOpenWeb)
        assertTrue(DecisionResult.SESSION_CHANGED.shouldOpenWeb)
    }
}
