package io.github.taosama.collie.ui

import io.github.taosama.collie.data.PendingDecision

/** Opening a draft is a takeover: request cancellation before exposing the reply sheet. */
internal fun openDecisionReply(
    item: PendingDecision,
    summaryFallback: String,
    replySubmitting: Boolean,
    onCancelAutoPick: (String) -> Unit,
    onOpen: (ReplySheetTarget) -> Unit,
) {
    if (replySubmitting) return
    if (item.autoPick != null) onCancelAutoPick(item.id)
    onOpen(ReplySheetTarget(item.id, item.summary.ifBlank { summaryFallback }))
}
