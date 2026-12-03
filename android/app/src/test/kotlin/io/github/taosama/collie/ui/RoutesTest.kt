package io.github.taosama.collie.ui

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class RoutesTest {
    @Test fun encodesPaneDeliveryAndInboxSeparately() {
        assertEquals("#/d/e123", Routes.decision("e123"))
        assertEquals("#/d/pane/p-1%40remote", Routes.paneDecision("p-1@remote"))
        assertEquals("#/collie?delivery=tasks%2Fa%20b.md", Routes.delivery("tasks/a b.md"))
        assertEquals("#/auto/memory?file=tasks%2Fdone%2Fa.md", Routes.task("tasks/done/a.md"))
        assertEquals("#/inbox/larkx/a%2Fb/thread-one", Routes.inbox("larkx", "a/b", "thread-one"))
        assertTrue(Routes.valid(Routes.inbox("larkx", "a/b", "thread-one")!!))
        assertTrue(Routes.valid(Routes.delivery("tasks/阶段 (一).md")!!))
    }

    @Test fun rejectsNonCollieRoutesAndUnsafeTaskPaths() {
        for (route in listOf(
            "https://example.org", "#//example.org", "#/collie?entry=e1&delivery=a",
            "#/collie?delivery=tasks%2F..%2Fa.md", "#/collie?delivery=%2Ftasks%2Fa.md",
            "#/auto/memory?file=tasks%2Fa%00.md", "#/p/%ZZ", "#/inbox/c//t",
        )) assertFalse(route, Routes.valid(route))
        assertNull(Routes.inbox("channel", "a/b", "thread-one"))
        assertEquals("#/inbox/channel/a%21b", Routes.inbox("channel", "a!b"))
        assertNull(Routes.delivery("tasks/done/a.md"))
        assertNull(Routes.task("tasks/sub/a.md"))
        assertNull(Routes.task("tasks/a\\b.md"))
    }
}
