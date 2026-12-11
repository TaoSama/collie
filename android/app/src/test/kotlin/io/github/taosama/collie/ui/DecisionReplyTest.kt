package io.github.taosama.collie.ui

import io.github.taosama.collie.data.AutoPick
import io.github.taosama.collie.data.PendingDecision
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Test
import java.time.Instant

class DecisionReplyTest {
    @Test
    fun openingDraftCancelsAutoPickBeforeOpeningSheet() {
        val item = PendingDecision(
            id = "e1",
            summary = "Choose the next step",
            autoPick = AutoPick(
                choice = "Continue",
                deadline = Instant.parse("2026-12-12T00:00:30Z"),
            ),
        )
        val events = mutableListOf<String>()

        openDecisionReply(
            item = item,
            summaryFallback = "Fallback",
            replySubmitting = false,
            onCancelAutoPick = { id -> events += "cancel:$id" },
            onOpen = { target ->
                events += "open:${target.id}"
                assertEquals("Choose the next step", target.summary)
            },
        )

        assertEquals(listOf("cancel:e1", "open:e1"), events)
    }

    @Test
    fun openingDraftForOrdinaryCardDoesNotCallCancel() {
        var cancelCalled = false
        var opened: ReplySheetTarget? = null
        openDecisionReply(
            item = PendingDecision(id = "e2"),
            summaryFallback = "Fallback summary",
            replySubmitting = false,
            onCancelAutoPick = { cancelCalled = true },
            onOpen = { opened = it },
        )

        assertFalse(cancelCalled)
        assertEquals(ReplySheetTarget("e2", "Fallback summary"), opened)
    }

    @Test
    fun submittingReplyDoesNotOpenAnotherSheetOrCancel() {
        var opened = false
        openDecisionReply(
            item = PendingDecision(
                id = "e3",
                autoPick = AutoPick("Continue", Instant.parse("2026-12-12T00:00:30Z")),
            ),
            summaryFallback = "Fallback",
            replySubmitting = true,
            onCancelAutoPick = { throw AssertionError("cancel must not be called") },
            onOpen = { opened = true },
        )

        assertFalse(opened)
    }
}
