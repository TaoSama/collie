package io.github.taosama.collie.notification

import android.app.Activity
import android.app.Notification
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import android.util.Log
import androidx.activity.ComponentActivity
import androidx.activity.viewModels
import androidx.lifecycle.ViewModel
import androidx.lifecycle.lifecycleScope
import io.github.taosama.collie.CollieApplication
import io.github.taosama.collie.R
import io.github.taosama.collie.data.PendingDecision
import io.github.taosama.collie.sync.DecisionAction
import io.github.taosama.collie.sync.DecisionResult
import io.github.taosama.collie.sync.nativeChoices
import io.github.taosama.collie.ui.Routes
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.filterNotNull
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull

private const val ACTION = "io.github.taosama.collie.action.DECIDE_NOTIFICATION"
private const val AUTHORITY = "decide"
private const val SCHEME = "collie-notification"
private const val CHOICE = "choice"
private const val ACTION_TIMEOUT_MILLIS = 9_000L
private const val TAG = "CollieNotificationAction"
private val scopeHash = Regex("[a-f0-9]{64}")

internal fun addDecisionNotificationActions(
    context: Context,
    builder: Notification.Builder,
    scope: String,
    decision: PendingDecision,
) {
    if (Routes.decision(decision.id) == null) return
    if (decision.canAcknowledge) {
        builder.addAction(decisionAction(context, scope, DecisionAction(decision.id)))
    } else {
        decision.nativeChoices.forEach {
            builder.addAction(decisionAction(context, scope, DecisionAction(decision.id, it)))
        }
    }
}

private fun decisionAction(context: Context, scope: String, action: DecisionAction): Notification.Action {
    val data = Uri.Builder().scheme(SCHEME).authority(AUTHORITY)
        .appendPath(scope).appendPath(action.id).appendPath(action.actionKey()).build()
    val intent = Intent(context, DecisionNotificationActivity::class.java).setAction(ACTION).setData(data)
        .putExtra(CHOICE, action.choice)
        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    val pending = PendingIntent.getActivity(
        context, 0, intent, PendingIntent.FLAG_IMMUTABLE,
    )
    return Notification.Action.Builder(null, action.choice ?: context.getString(R.string.decision_acknowledged), pending)
        .setAuthenticationRequired(true)
        .apply {
            if (action.choice == null) setSemanticAction(Notification.Action.SEMANTIC_ACTION_MARK_AS_READ)
        }
        .build()
}

internal data class ScopedNotificationDecision(val scope: String, val action: DecisionAction) {
    val route: String get() = requireNotNull(Routes.decision(action.id))

    companion object {
        fun from(scope: String, id: String, key: String, choice: String?): ScopedNotificationDecision? {
            if (!scopeHash.matches(scope) || Routes.decision(id)?.let(Routes::valid) != true ||
                choice?.isBlank() == true
            ) return null
            val action = DecisionAction(id, choice)
            return if (key == action.actionKey()) ScopedNotificationDecision(scope, action) else null
        }
    }
}

internal fun DecisionAction.actionKey(): String = if (choice == null) "ack" else noticeDigest(choice)

internal val DecisionResult.shouldOpenWeb: Boolean
    get() = when (this) {
        DecisionResult.ACKNOWLEDGED, DecisionResult.CHOSEN, DecisionResult.IN_FLIGHT -> false
        else -> true
    }

private fun requestFrom(intent: Intent): ScopedNotificationDecision? {
    val data = intent.data ?: return null
    if (intent.action != ACTION || data.scheme != SCHEME || data.authority != AUTHORITY) return null
    val path = data.pathSegments
    if (path.size != 3) return null
    return ScopedNotificationDecision.from(path[0], path[1], path[2], intent.getStringExtra(CHOICE))
}

// The system opens this activity directly. Android blocks activities launched
// by a notification's receiver when no activity was opened by the user.
class DecisionNotificationActivity : ComponentActivity() {
    private val dispatch: DecisionNotificationDispatch by viewModels()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val request = requestFrom(intent)
        if (request == null) {
            finish()
            return
        }
        dispatch.send(applicationContext, requireNotNull(intent.data), request.action.choice)
        lifecycleScope.launch {
            if (dispatch.openWeb.filterNotNull().first()) {
                startActivity(Routes.intent(this@DecisionNotificationActivity, request.route, request.scope))
            }
            finish()
        }
    }
}

internal class DecisionNotificationDispatch : ViewModel() {
    val openWeb = MutableStateFlow<Boolean?>(null)
    private var sent = false

    fun send(context: Context, data: Uri, choice: String?) {
        if (sent) return
        sent = true
        val request = Intent(context, DecisionNotificationReceiver::class.java).setAction(ACTION).setData(data)
            .putExtra(CHOICE, choice)
            .addFlags(Intent.FLAG_RECEIVER_FOREGROUND)
        val result = object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent) {
                openWeb.value = resultCode != Activity.RESULT_OK
            }
        }
        try {
            context.sendOrderedBroadcast(request, null, result, null, Activity.RESULT_CANCELED, null, null)
        } catch (error: SecurityException) {
            Log.w(TAG, "Could not dispatch the notification action", error)
            openWeb.value = true
        }
    }
}

class DecisionNotificationReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (!isOrderedBroadcast) return
        val request = requestFrom(intent) ?: return
        val result = goAsync()
        val runtime = (context.applicationContext as CollieApplication).runtime
        runtime.appScope.launch {
            try {
                val outcome = withTimeoutOrNull(ACTION_TIMEOUT_MILLIS) {
                    val action = request.action
                    if (action.choice == null) runtime.acknowledge(action.id, request.scope)
                    else runtime.decide(action.id, action.choice, request.scope)
                }
                if (outcome?.shouldOpenWeb == false) result.resultCode = Activity.RESULT_OK
            } catch (error: CancellationException) {
                throw error
            } catch (error: RuntimeException) {
                Log.w(TAG, "Could not process the notification action", error)
            } finally {
                result.finish()
            }
        }
    }
}
