package io.github.taosama.collie.sync

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

internal const val TASKS_VERSION_DEBOUNCE_MILLIS = 300L
internal const val OVERVIEW_FALLBACK_INTERVAL_MILLIS = 6_000L
internal const val OVERVIEW_STEADY_INTERVAL_MILLIS = 30_000L

/**
 * Debounces Hub `tasks-version` SSE invalidations and tracks whether the connected Hub emits
 * `tasks-version` so [ForegroundSync] can slow its fallback overview cadence from 6s to 30s
 * once invalidations are confirmed live.
 */
internal class TaskVersionDebouncer(
    private val scope: CoroutineScope,
    private val debounceMillis: Long = TASKS_VERSION_DEBOUNCE_MILLIS,
    initialSeen: Boolean = false,
    private val onSeen: () -> Unit = {},
    private val onRefresh: suspend () -> Unit,
) {
    @Volatile
    var seenTasksVersion: Boolean = initialSeen
        private set

    private var lastVersion: String? = null
    private var pendingJob: Job? = null

    fun onVersion(version: String) {
        val clean = version.trim()
        if (clean.isEmpty()) return
        if (!seenTasksVersion) {
            seenTasksVersion = true
            onSeen()
        }
        val previous = lastVersion
        if (previous == null) {
            // The initial SSE tasks-version accompanies the startup requestSync(); record the
            // baseline without triggering a redundant fetch immediately on connect.
            lastVersion = clean
            return
        }
        if (clean == previous) return
        lastVersion = clean
        pendingJob?.cancel()
        pendingJob = scope.launch {
            delay(debounceMillis)
            onRefresh()
        }
    }

    fun overviewIntervalMillis(): Long =
        if (seenTasksVersion) OVERVIEW_STEADY_INTERVAL_MILLIS else OVERVIEW_FALLBACK_INTERVAL_MILLIS

    fun cancel() {
        pendingJob?.cancel()
        pendingJob = null
    }
}

/**
 * Targeted refresh for `tasks-version` SSE invalidations: fetches only `Feed.TASKS` and
 * `Feed.COMPLETED` and applies them through the existing versioned snapshot pipeline without
 * expanding [CompanionRuntime].
 */
internal suspend fun CompanionRuntime.syncTasksAndCompleted(session: PairedSession) {
    if (paired.value !== session) return
    val version = nextVersion(session)
    val payloads = fetch.readTasksAndCompleted(session.credentials)
    if (payloads.isNotEmpty()) {
        apply(session, version, payloads)
    }
}
