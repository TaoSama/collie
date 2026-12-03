package io.github.taosama.collie.sync

import androidx.annotation.StringRes
import io.github.taosama.collie.R
import io.github.taosama.collie.data.PendingDecision
import org.json.JSONObject

internal const val MAX_NATIVE_CHOICES = 3

internal val PendingDecision.nativeChoices: List<String>
    get() = if (options.isNativeChoiceList()) options else emptyList()

internal data class DecisionAction(val id: String, val choice: String? = null) {
    fun matches(pending: PendingDecision): Boolean = pending.id == id && if (choice == null) {
        pending.canAcknowledge
    } else {
        choice in pending.nativeChoices
    }

    fun matchesOpen(detail: JSONObject): Boolean {
        if (detail.opt("id") != id || detail.opt("status") != "open") return false
        val choices = detail.optJSONArray("options")
        return if (choice == null) {
            detail.opt("kind") == "check" && (!detail.has("options") || choices?.length() == 0)
        } else {
            val options = choices?.let { values ->
                (0 until values.length()).map { values.opt(it) as? String ?: return false }
            }.orEmpty()
            detail.opt("kind") == "options" && options.isNativeChoiceList() && choice in options
        }
    }
}

private fun List<String>.isNativeChoiceList(): Boolean =
    size in 1..MAX_NATIVE_CHOICES && all { it.isNotBlank() } && distinct().size == size

enum class DecisionPhase { CHECKING, SUBMITTING }

enum class DecisionResult(@get:StringRes val message: Int? = null) {
    ACKNOWLEDGED(R.string.decision_acknowledged),
    CHOSEN(R.string.decision_chosen),
    ALREADY_CLOSED(R.string.decision_already_closed),
    CHANGED(R.string.decision_changed),
    STILL_OPEN(R.string.decision_still_open),
    UNVERIFIED(R.string.decision_unverified),
    SESSION_CHANGED,
    IN_FLIGHT,
}
