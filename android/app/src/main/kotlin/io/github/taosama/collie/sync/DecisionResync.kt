package io.github.taosama.collie.sync

import android.util.Log
import io.github.taosama.collie.data.HubHttpException
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch
import org.json.JSONObject
import java.io.IOException

/**
 * While the event stream is held open, the decision snapshot is also re-read on a tiered cadence so
 * a missed or stalled stream frame cannot keep a closed decision on the screen, island, or bar.
 */
internal const val DECISION_RESYNC_FOREGROUND_PENDING_MILLIS = 3_000L
internal const val DECISION_RESYNC_BACKGROUND_PENDING_MILLIS = 8_000L
internal const val DECISION_RESYNC_IDLE_MILLIS = 25_000L

internal const val SYNC_LOG_TAG = "CollieSync"

internal data class DecisionResyncCadence(
    val foregroundPendingMillis: Long = DECISION_RESYNC_FOREGROUND_PENDING_MILLIS,
    val backgroundPendingMillis: Long = DECISION_RESYNC_BACKGROUND_PENDING_MILLIS,
    val idleMillis: Long = DECISION_RESYNC_IDLE_MILLIS,
) {
    fun intervalMillis(visible: Boolean, hasPending: Boolean): Long = when {
        !hasPending -> idleMillis
        visible -> foregroundPendingMillis
        else -> backgroundPendingMillis
    }

    companion object {
        fun fixed(intervalMillis: Long) = DecisionResyncCadence(
            foregroundPendingMillis = intervalMillis,
            backgroundPendingMillis = intervalMillis,
            idleMillis = intervalMillis,
        )
    }
}

internal fun CompanionRuntime.decisionResyncIntervals(
    session: PairedSession,
    cadence: DecisionResyncCadence = DecisionResyncCadence(),
): Flow<Long> = combine(
    visible,
    state.map { it.scopeKey == session.scope && it.dashboard.pending.isNotEmpty() }.distinctUntilChanged(),
) { isVisible, hasPending ->
    cadence.intervalMillis(visible = isVisible, hasPending = hasPending)
}.distinctUntilChanged()

/**
 * Runs until cancelled with the stream session and immediately reschedules whenever visibility or
 * pending presence changes. A failed read waits for the next interval rather than tearing down a
 * stream that may still be healthy; only a revoked session ends the session.
 */
internal suspend fun CompanionRuntime.resyncDecisions(
    session: PairedSession,
    cadence: DecisionResyncCadence = DecisionResyncCadence(),
) {
    decisionResyncIntervals(session, cadence).collectLatest { intervalMillis ->
        while (true) {
            delay(intervalMillis)
            try {
                refreshDecisions(session, DecisionSource.RESYNC)
            } catch (error: IOException) {
                if (error is HubHttpException && error.status == 401) throw error
                Log.w(SYNC_LOG_TAG, "Decision resync failed; retrying next interval", error)
            }
        }
    }
}

internal fun CompanionRuntime.refreshDecisionsOnForeground(session: PairedSession) {
    appScope.launch {
        try {
            refreshDecisions(session, DecisionSource.CHECK)
        } catch (error: IOException) {
            Log.w(SYNC_LOG_TAG, "Foreground decision refresh failed", error)
        }
    }
}

internal enum class DecisionSource { STREAM, RESYNC, CHECK }

internal suspend fun CompanionRuntime.refreshDecisions(session: PairedSession, source: DecisionSource): Boolean {
    val version = nextVersion(session)
    return applyDecisions(session, version, fetch.read(session.credentials, Feed.SUPER), source)
}

/**
 * Applies a decision snapshot and logs only when it was dropped or changed what is shown, so a
 * device log tells a stream that never delivered (RESYNC changed it) from one that delivered but
 * was not applied, and from one applied whose island did not follow (see the SuperX post log).
 */
internal suspend fun CompanionRuntime.applyDecisions(
    session: PairedSession,
    version: Long,
    payload: JSONObject,
    source: DecisionSource,
): Boolean {
    val before = pendingIds(session)
    val applied = apply(session, version, mapOf(Feed.SUPER to payload))
    val after = pendingIds(session)
    when {
        !applied -> Log.i(SYNC_LOG_TAG, "Decision snapshot from $source not applied (superseded or session changed)")
        before != after -> Log.i(
            SYNC_LOG_TAG,
            "Decision snapshot from $source applied pending=${after.size} " +
                "closed=${(before - after.toSet()).joinToString(",")} opened=${(after - before.toSet()).joinToString(",")}",
        )
    }
    return applied
}

private fun CompanionRuntime.pendingIds(session: PairedSession): List<String> =
    state.value.takeIf { it.scopeKey == session.scope }?.dashboard?.pending?.map { it.id }.orEmpty()
