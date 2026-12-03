package io.github.taosama.collie.widget

import io.github.taosama.collie.data.BlockedPane
import io.github.taosama.collie.data.Dashboard
import io.github.taosama.collie.data.DeliveryBranch
import io.github.taosama.collie.data.DeliveryItem
import io.github.taosama.collie.data.InboxItem
import io.github.taosama.collie.data.PendingDecision
import io.github.taosama.collie.data.TaskItem
import io.github.taosama.collie.ui.Routes
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class MailboxRowsTest {
    private val task = "tasks/sample review.md"
    private val dashboard = Dashboard(
        pending = listOf(
            PendingDecision(id = "e123", summary = "Build complete", check = true, taskPath = task),
            PendingDecision(id = "e124", summary = "Choose approach", options = listOf("One", "Two")),
        ),
        blocked = listOf(
            BlockedPane(id = "pane@node-a", sig = "current"),
            BlockedPane(id = "pane-other"),
        ),
        tasks = listOf(
            TaskItem(
                path = task, title = "Review", status = "review",
                delivery = DeliveryItem(branch = DeliveryBranch("sample-branch", "", "", "")),
            ),
        ),
        inbox = listOf(InboxItem(id = "example:team", channel = "example", chat = "team", unread = 2)),
    )

    @Test fun decisionRowsOnlyExposeQuickConfirmationForCheckItems() {
        val rows = dashboard.mailboxRows(WidgetConfig(), WidgetSize.WIDE_TALL, 1f, "test").selected

        assertEquals(Routes.decision("e123"), rows[0].route)
        assertEquals("e123", rows[0].checkId)
        assertEquals(Routes.decision("e124"), rows[1].route)
        assertNull(rows[1].checkId)
        assertEquals(Routes.paneDecision("pane@node-a"), rows[2].route)
        assertNull(rows[2].checkId)
        assertEquals(Routes.pane("pane-other"), rows[3].route)
        assertEquals("#/collie?delivery=tasks%2Fsample%20review.md", rows[4].route)
    }

    @Test fun mixedCheckFlagDoesNotExposeOptionSubmission() {
        val mixed = PendingDecision(id = "e200", check = true, options = listOf("One"))
        val rows = Dashboard(pending = listOf(mixed)).mailboxRows(WidgetConfig(), WidgetSize.WIDE_MEDIUM, 1f, "test")
        assertNull(rows.selected.single().checkId)
    }

    @Test fun inexactOrRetiredFilterDoesNotLeakUnrelatedRows() {
        val config = WidgetConfig(filter = WidgetFilter.bound(WidgetFilterType.TASK, "current", task))
        val rows = dashboard.mailboxRows(config, WidgetSize.WIDE_TALL, 1f, "current")
        val retired = dashboard.mailboxRows(config, WidgetSize.WIDE_TALL, 1f, "retired")

        assertEquals(1, rows.pendingCount)
        assertEquals(listOf(WidgetModule.PENDING, WidgetModule.TASKS), rows.selected.map { it.module })
        assertEquals(MailboxRows(0, emptyList()), retired)
    }

    @Test fun inboxSelectionAndHiddenDecisionCountAreLocalToWidget() {
        val config = WidgetConfig(modules = setOf(WidgetModule.INBOX), categoryName = WidgetCategory.INBOX.name)
        val rows = dashboard.mailboxRows(config, WidgetSize.WIDE_MEDIUM, 1f, "test")
        assertEquals(0, rows.pendingCount)
        assertEquals("#/inbox/example/team", rows.selected.single().route)
    }
}
