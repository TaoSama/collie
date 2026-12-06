package io.github.taosama.collie.sync

import io.github.taosama.collie.data.HubHttpException
import java.io.IOException
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class SyncPolicyTest {
    @Test fun slowRestSnapshotCannotReplaceNewerStreamState() {
        val versions = FeedVersions()
        val rest = versions.start()
        val stream = versions.start()
        assertTrue(versions.accepts(Feed.SUPER, stream))
        assertFalse(versions.accepts(Feed.SUPER, rest))
        assertTrue(versions.accepts(Feed.STATE, rest))
        assertTrue(versions.accepts(Feed.SUPER, versions.start()))
    }

    @Test fun intermittentConnectionsEscalateUntilAStableWindow() {
        val backoff = ReconnectBackoff()
        assertEquals(1_000L, backoff.next(1_000L, 0.5))
        assertEquals(2_000L, backoff.next(2_000L, 0.5))
        assertEquals(4_000L, backoff.next(1_000L, 0.5))
        assertEquals(1_000L, backoff.next(45_000L, 0.5))
    }

    @Test fun reconnectDelayDoublesThenCapsAndAppliesJitter() {
        assertEquals(1_000L, SyncPolicy.backoffMillis(0, 0.5))
        assertEquals(2_000L, SyncPolicy.backoffMillis(1, 0.5))
        assertEquals(4_000L, SyncPolicy.backoffMillis(2, 0.5))
        assertEquals(60_000L, SyncPolicy.backoffMillis(20, 1.0))
        assertTrue(SyncPolicy.backoffMillis(4, 0.0) < SyncPolicy.backoffMillis(4, 1.0))
    }

    @Test fun single401RequiresSecond401FromVerifySessionBeforeRevoking() = runBlocking {
        var calls = 0
        // Second check returns 200 OK -> transient 401 must not revoke pairing.
        assertFalse(SyncPolicy.confirmSessionRevoked(delayMillis = 10L) { calls++ })
        assertEquals(1, calls)

        // Second check returns non-401 HTTP error (e.g. 502 during Hub restart) -> keep pairing.
        assertFalse(SyncPolicy.confirmSessionRevoked(delayMillis = 10L) { throw HubHttpException(502) })

        // Second check fails with IOException -> keep pairing and retry offline.
        assertFalse(SyncPolicy.confirmSessionRevoked(delayMillis = 10L) { throw IOException("reset") })

        // Second check also returns 401 -> confirmed revocation.
        assertTrue(SyncPolicy.confirmSessionRevoked(delayMillis = 10L) { throw HubHttpException(401) })
    }
}
