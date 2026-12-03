package io.github.taosama.collie.sync

import io.github.taosama.collie.data.HubHttpException
import io.github.taosama.collie.data.PendingDecision
import kotlinx.coroutines.test.runTest
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException
import java.time.Instant

class CheckProtocolTest {
    private val open = JSONObject("""{"id":"e1","kind":"check","status":"open"}""")

    @Test fun freshCheckPostsOnlyAfterMatchingOpenCheck() = runTest {
        val calls = mutableListOf<String>()
        val flow = CheckProtocol(
            readDecision = { calls.add("detail:$it"); open },
            refreshPending = { error("unexpected refresh") },
            postCheck = { calls.add("post:$it"); JSONObject().put("ok", true) },
            isCurrent = { true },
        )
        assertEquals(CheckResult.ACKNOWLEDGED, flow.run("e1", fresh = true))
        assertEquals(listOf("detail:e1", "post:e1"), calls)
    }

    @Test fun staleSnapshotRefreshesAndRequiresAnotherTap() = runTest {
        val flow = CheckProtocol(
            readDecision = { error("unexpected detail") },
            refreshPending = { true },
            postCheck = { error("unexpected submit") },
            isCurrent = { true },
        )
        assertEquals(CheckResult.REFRESHED, flow.run("e1", fresh = false))
    }

    @Test fun bothConflictAndMissingResponseReconcileWithoutPostingAgain() = runTest {
        for (status in listOf(409, 404)) {
            var decisions = 0
            var posts = 0
            var lists = 0
            val flow = CheckProtocol(
                readDecision = {
                    if (decisions++ == 0) open else throw HubHttpException(404)
                },
                refreshPending = { lists++; false },
                postCheck = { posts++; throw HubHttpException(status) },
                isCurrent = { true },
            )
            assertEquals(CheckResult.ALREADY_CLOSED, flow.run("e1", fresh = true))
            assertEquals(2, decisions)
            assertEquals(1, lists)
            assertEquals(1, posts)
        }
    }

    @Test fun uncertainOfflineReceiptRetainsCacheAndDoesNotRetry() = runTest {
        var posts = 0
        val flow = CheckProtocol(
            readDecision = { if (posts == 0) open else throw IOException("offline") },
            refreshPending = { throw IOException("offline") },
            postCheck = { posts++; throw IOException("response lost") },
            isCurrent = { true },
        )
        assertEquals(CheckResult.UNVERIFIED, flow.run("e1", fresh = true))
        assertEquals(1, posts)
    }

    @Test fun changedPairingAndOptionCannotPost() = runTest {
        var current = true
        val flow = CheckProtocol(
            readDecision = { current = false; open },
            refreshPending = { error("unexpected refresh") },
            postCheck = { error("old scope submit") },
            isCurrent = { current },
        )
        assertEquals(CheckResult.SESSION_CHANGED, flow.run("e1", fresh = true))
        val option = CheckProtocol(
            readDecision = { JSONObject("""{"id":"e1","kind":"options","status":"open"}""") },
            refreshPending = { true },
            postCheck = { error("option cannot be submitted") },
            isCurrent = { true },
        )
        assertEquals(CheckResult.CHANGED, option.run("e1", fresh = true))
    }

    @Test fun twoMinuteFreshnessAndPairScopedDuplicateGuard() {
        val now = Instant.parse("2026-12-01T10:00:00Z")
        assertFalse(SyncPolicy.checkIsFresh(now, null))
        assertFalse(SyncPolicy.checkIsFresh(now, now.plusSeconds(1)))
        assertFalse(SyncPolicy.checkIsFresh(now, now.minusSeconds(120)))
        assertTrue(SyncPolicy.checkIsFresh(now, now.minusSeconds(119)))
        assertTrue(SyncPolicy.allowsCheck(PendingDecision("e1", check = true)))
        assertFalse(SyncPolicy.allowsCheck(PendingDecision("e1", check = true, options = listOf("Accept"))))
        val pairOne = CheckInFlight()
        val pairTwo = CheckInFlight()
        assertTrue(pairOne.begin("e1"))
        assertFalse(pairOne.begin("e1"))
        assertTrue(pairTwo.begin("e1"))
        pairOne.end("e1")
        assertTrue(pairOne.begin("e1"))
    }
}
