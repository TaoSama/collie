package io.github.taosama.collie.sync

import android.util.Log
import io.github.taosama.collie.data.HubHttpException
import kotlinx.coroutines.delay
import org.json.JSONObject
import java.io.IOException

/**
 * While the event stream is held open, the decision snapshot is also re-read on this cadence so a
 * missed or stalled stream frame cannot keep a closed decision on the island or the keep-alive bar.
 */
internal const val DECISION_RESYNC_INTERVAL_MILLIS = 20_000L

internal const val SYNC_LOG_TAG = "CollieSync"

/**
 * Runs until cancelled with the stream session. A failed read waits for the next interval rather
 * than tearing down a stream that may still be healthy; only a revoked session ends the session.
 */
internal suspend fun CompanionRuntime.resyncDecisions(
    session: PairedSession,
    intervalMillis: Long = DECISION_RESYNC_INTERVAL_MILLIS,
) {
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
