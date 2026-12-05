package io.github.taosama.collie.notification

import io.github.taosama.collie.data.CompanionStatusCounts
import org.junit.Assert.assertEquals
import org.junit.Test

class StatusCapsuleTest {
    private fun counts(
        pending: Int = 0,
        reply: Int = 0,
        running: Int = 0,
        done: Int = 0,
    ) = CompanionStatusCounts(
        pendingConfirm = pending,
        awaitingReply = reply,
        inProgress = running,
        completedToday = done,
        onlineComputers = 7,
        totalComputers = 7,
    )

    @Test
    fun priorityIsPendingThenReplyThenRunningThenIdle() {
        assertEquals(CapsuleTone.Pending, selectStatusCapsule(counts(pending = 1, reply = 2, running = 4)).tone)
        assertEquals(1, selectStatusCapsule(counts(pending = 1, reply = 2, running = 4)).count)

        val reply = selectStatusCapsule(counts(reply = 2, running = 4))
        assertEquals(CapsuleTone.Reply, reply.tone)
        assertEquals(2, reply.count)

        val running = selectStatusCapsule(counts(running = 4, done = 6))
        assertEquals(CapsuleTone.Running, running.tone)
        assertEquals(4, running.count)

        val idle = selectStatusCapsule(counts(done = 6))
        assertEquals(CapsuleTone.Idle, idle.tone)
        assertEquals(0, idle.count)
    }

    @Test
    fun compactCountCapsAt99Plus() {
        assertEquals("0", compactCount(0))
        assertEquals("1", compactCount(1))
        assertEquals("99", compactCount(99))
        assertEquals("99+", compactCount(100))
        assertEquals("99+", compactCount(120))
    }
}
