package io.github.taosama.collie.notification.vivo

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.util.Log
import io.github.taosama.collie.CollieApplication
import io.github.taosama.collie.notification.ScopedNotificationDecision
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull

/**
 * Receives taps on the SuperX template-8 option buttons.
 *
 * Each button PendingIntent carries the same scope / decision / action-key / choice identity
 * as the ordinary notification actions. The intent is validated through
 * [ScopedNotificationDecision] (same scope hash, route id and choice hash checks) and then handed
 * to the exact same CompanionRuntime decision path — check freshness, submit to the Hub,
 * reconcile the snapshot, re-render notifications — that the transparent
 * DecisionNotificationActivity uses for the standard notification buttons.
 *
 * A broadcast destination is used instead of an Activity so tapping an island option stays
 * silent (no activity flash, no vendor impersonation dialog) and the island card updates from
 * the resulting snapshot refresh.
 */
internal class SuperXDecisionReceiver : BroadcastReceiver() {

    override fun onReceive(context: Context, intent: Intent) {
        val request = requestFrom(intent)
        if (request == null) {
            Log.w(VivoSuperX.LOG_TAG, "SuperX button intent failed validation: $intent")
            return
        }
        val application = context.applicationContext as? CollieApplication
        if (application == null) {
            Log.w(VivoSuperX.LOG_TAG, "CollieApplication unavailable while handling SuperX decision")
            return
        }

        val pendingResult = goAsync()
        application.runtime.appScope.launch {
            try {
                // Stay inside the BroadcastReceiver goAsync budget (~10s). The runtime performs
                // the write on its own appScope, so a timeout here only stops waiting; the
                // decision still lands and the snapshot refresh re-renders the island.
                val result = withTimeoutOrNull(DECISION_WAIT_MILLIS) {
                    if (request.action.choice == null) {
                        application.runtime.acknowledge(request.action.id, request.scope)
                    } else {
                        application.runtime.decide(request.action.id, request.action.choice, request.scope)
                    }
                }
                Log.i(
                    VivoSuperX.LOG_TAG,
                    "SuperX decision submitted id=${request.action.id} " +
                        "choice=${request.action.choice ?: "<ack>"} result=${result ?: "TIMEOUT"} " +
                        "scope=${request.scope.take(SCOPE_PREFIX_LENGTH)}…",
                )
            } catch (error: CancellationException) {
                throw error
            } catch (error: Exception) {
                // The runtime already maps Hub/IO failures to DecisionResult; this guards the
                // coroutine so the goAsync result is always finished.
                Log.w(VivoSuperX.LOG_TAG, "SuperX decision processing failed", error)
            } finally {
                pendingResult.finish()
            }
        }
    }

    private fun requestFrom(intent: Intent): ScopedNotificationDecision? {
        val scope = intent.getStringExtra(EXTRA_SCOPE) ?: return null
        val decisionId = intent.getStringExtra(EXTRA_DECISION_ID) ?: return null
        val actionKey = intent.getStringExtra(EXTRA_ACTION_KEY) ?: return null
        val choice = intent.getStringExtra(EXTRA_CHOICE)
        return ScopedNotificationDecision.from(scope, decisionId, actionKey, choice)
    }

    companion object {
        const val ACTION_SUPERX_DECISION = "io.github.taosama.collie.action.SUPERX_DECISION"

        const val EXTRA_SCOPE = "collie.superx.scope"
        const val EXTRA_DECISION_ID = "collie.superx.decisionId"
        const val EXTRA_ACTION_KEY = "collie.superx.actionKey"
        const val EXTRA_CHOICE = "collie.superx.choice"

        private const val SCOPE_PREFIX_LENGTH = 8
        private const val DECISION_WAIT_MILLIS = 9_000L
    }
}
