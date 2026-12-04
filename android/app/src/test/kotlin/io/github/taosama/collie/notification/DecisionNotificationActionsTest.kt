package io.github.taosama.collie.notification

import io.github.taosama.collie.data.PendingDecision
import io.github.taosama.collie.sync.DecisionAction
import io.github.taosama.collie.sync.DecisionResult
import io.github.taosama.collie.sync.nativeChoices
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.async
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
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

    @Test fun notificationActionsShareTheOrdinaryButtonPolicy() {
        // Check-only decision -> a single acknowledge action bound to the same id.
        val ack = PendingDecision("e12", check = true)
        assertEquals(listOf(DecisionAction("e12")), ack.notificationActions())

        // Choice decision -> one action per native option, in order.
        val choices = listOf("同意", "稍后", "拒绝")
        val options = PendingDecision("e13", options = choices)
        assertEquals(choices.map { DecisionAction("e13", it) }, options.notificationActions())

        // Malformed route id, over-long/duplicate option lists and bare decisions yield no actions.
        assertTrue(PendingDecision("bad-id", check = true).notificationActions().isEmpty())
        assertTrue(PendingDecision("e14", options = choices + "第四个").notificationActions().isEmpty())
        assertTrue(PendingDecision("e14", options = listOf("批准", "批准")).notificationActions().isEmpty())
        assertTrue(PendingDecision("e15").notificationActions().isEmpty())
    }

    @Test fun failuresOpenTheWebAndConfirmedOrInFlightWritesDoNot() {
        assertFalse(DecisionResult.ACKNOWLEDGED.shouldOpenWeb)
        assertFalse(DecisionResult.CHOSEN.shouldOpenWeb)
        assertFalse(DecisionResult.IN_FLIGHT.shouldOpenWeb)
        assertTrue(DecisionResult.CHANGED.shouldOpenWeb)
        assertTrue(DecisionResult.ALREADY_CLOSED.shouldOpenWeb)
        assertTrue(DecisionResult.UNVERIFIED.shouldOpenWeb)
        assertFalse(DecisionResult.SESSION_CHANGED.shouldOpenWeb)
    }

    @Test fun consecutiveTapsKeepTheirDecisionAndScopeWhileOnlyTheLatestResultMayNavigate() = runTest {
        val dispatch = DecisionNotificationDispatch()
        val ack = ScopedNotificationDecision(scope, DecisionAction("e12"))
        val otherScope = "b".repeat(64)
        val option = ScopedNotificationDecision(otherScope, DecisionAction("e14", "批准"))
        val ackResult = CompletableDeferred<DecisionResult>()
        val requests = mutableListOf<ScopedNotificationDecision>()
        val acknowledge: suspend (String, String) -> DecisionResult = { id, key ->
            requests.add(ScopedNotificationDecision(key, DecisionAction(id)))
            ackResult.await()
        }
        val decide: suspend (String, String, String) -> DecisionResult = { id, choice, key ->
            requests.add(ScopedNotificationDecision(key, DecisionAction(id, choice)))
            DecisionResult.UNVERIFIED
        }

        dispatch.send(ack, this, acknowledge, decide)
        val first = requireNotNull(dispatch.active.value)
        dispatch.send(option, this, acknowledge, decide)
        val second = requireNotNull(dispatch.active.value)
        dispatch.send(ack, this, acknowledge, decide)
        val latest = requireNotNull(dispatch.active.value)
        assertSame(first.result, latest.result)
        dispatch.send(ack, this, acknowledge, decide)
        assertSame(latest, dispatch.active.value)

        assertEquals(DecisionResult.UNVERIFIED, second.result.await())
        assertFalse(dispatch.consume(second))
        ackResult.complete(DecisionResult.STILL_OPEN)
        assertEquals(DecisionResult.STILL_OPEN, latest.result.await())
        assertEquals(listOf(ack, option), requests)
        assertTrue(dispatch.consume(latest))
        assertFalse(dispatch.consume(latest))
        assertNull(dispatch.active.value)
    }

    @Test fun cancellingTheActivityWaiterDoesNotCancelTheAcceptedDecision() = runTest {
        val dispatch = DecisionNotificationDispatch()
        val request = ScopedNotificationDecision(scope, DecisionAction("e12"))
        val started = CompletableDeferred<Unit>()
        val release = CompletableDeferred<DecisionResult>()
        dispatch.send(
            request,
            this,
            acknowledge = { _, _ -> started.complete(Unit); release.await() },
            decide = { _, _, _ -> error("Unexpected choice") },
        )
        val submission = requireNotNull(dispatch.active.value)
        val waiter = async { submission.result.await() }
        started.await()
        waiter.cancelAndJoin()
        assertFalse(submission.result.isCancelled)
        release.complete(DecisionResult.ACKNOWLEDGED)
        assertEquals(DecisionResult.ACKNOWLEDGED, submission.result.await())
        assertTrue(dispatch.consume(submission))
    }
}
