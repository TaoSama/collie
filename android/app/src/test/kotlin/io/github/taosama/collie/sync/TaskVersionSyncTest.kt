package io.github.taosama.collie.sync

import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class TaskVersionSyncTest {

    @Test
    fun debouncesBurstsSwitchesFallbackIntervalAndSkipsInitialBaseline() {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        try {
            val calls = AtomicInteger(0)
            val refreshed = CountDownLatch(1)
            val debouncer = TaskVersionDebouncer(scope, debounceMillis = 50L) {
                calls.incrementAndGet()
                refreshed.countDown()
            }

            // Before any tasks-version arrives, fallback overview interval is 6s.
            assertFalse(debouncer.seenTasksVersion)
            assertEquals(OVERVIEW_FALLBACK_INTERVAL_MILLIS, debouncer.overviewIntervalMillis())

            // Initial baseline marks Hub as supporting tasks-version (interval slows to 30s)
            // without triggering a redundant fetch.
            debouncer.onVersion("1:aaaa")
            assertTrue(debouncer.seenTasksVersion)
            assertEquals(OVERVIEW_STEADY_INTERVAL_MILLIS, debouncer.overviewIntervalMillis())

            // Duplicate version is ignored.
            debouncer.onVersion("1:aaaa")

            // Burst of distinct versions collapses into a single debounced refresh.
            debouncer.onVersion("2:bbbb")
            debouncer.onVersion("3:cccc")
            debouncer.onVersion("4:dddd")

            assertTrue("debounced refresh should fire once", refreshed.await(2, TimeUnit.SECONDS))
            Thread.sleep(100)
            assertEquals(1, calls.get())
            debouncer.cancel()

            // Across a 5-minute auth reconnect, passing initialSeen=true retains steady 30s cadence.
            var seenCallbacks = 0
            val reconnected = TaskVersionDebouncer(
                scope = scope,
                debounceMillis = 50L,
                initialSeen = true,
                onSeen = { seenCallbacks++ },
            ) {}
            assertTrue(reconnected.seenTasksVersion)
            assertEquals(OVERVIEW_STEADY_INTERVAL_MILLIS, reconnected.overviewIntervalMillis())
            reconnected.onVersion("5:eeee")
            assertEquals(0, seenCallbacks)
            reconnected.cancel()
        } finally {
            scope.cancel()
        }
    }
}
