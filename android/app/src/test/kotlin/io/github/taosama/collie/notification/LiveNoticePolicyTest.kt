package io.github.taosama.collie.notification

import io.github.taosama.collie.data.BlockedPane
import io.github.taosama.collie.data.ChildCounts
import io.github.taosama.collie.data.Dashboard
import io.github.taosama.collie.data.LeaderItem
import io.github.taosama.collie.data.LeaderProgress
import io.github.taosama.collie.data.PendingDecision
import io.github.taosama.collie.data.TaskItem
import io.github.taosama.collie.data.WorkflowRun
import java.time.Duration
import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class LiveNoticePolicyTest {
    private val now = Instant.parse("2026-12-03T09:06:00Z")
    private val settings = NotificationSettings()
    private val fresh = Dashboard(pendingFetchedAt = now, stateFetchedAt = now, tasksFetchedAt = now)

    @Test
    fun `decisions lead and other pending objects are separate reminders`() {
        val snapshot = fresh.copy(
            pending = listOf(
                PendingDecision("e42", summary = "刚刚发来的待答", at = now),
                PendingDecision("e41", check = true, at = now.minusSeconds(30)),
            ),
            blocked = listOf(BlockedPane("pane@node", sig = "current")),
            leaders = listOf(LeaderItem("leader", state = "running")),
        )
        val plan = noticePlan(snapshot, settings.copy(followedIds = setOf("leader")), now)
        val main = requireNotNull(plan.primary)
        assertEquals("#/d/e42", main.route)
        assertEquals("2待审", main.capsule)
        assertEquals(2, main.pendingCount)
        assertEquals(listOf("#/d/e41", "#/d/pane/pane%40node"), plan.reminders.map { it.route })
    }

    @Test
    fun `cleared and dismissed items yield to the next current activity`() {
        val snapshot = fresh.copy(
            pending = listOf(PendingDecision("e41")),
            blocked = listOf(BlockedPane("pane@node", sig = "current")),
            leaders = listOf(LeaderItem("leader", state = "running", card = "e50")),
        )
        val dismissed = setOf("decision:e41", "terminal:pane@node:old")
        val afterDismissal = noticePlan(snapshot, settings, now, dismissed::contains)
        assertEquals("terminal:pane@node:current", afterDismissal.primary?.key)
        assertEquals("卡确认", afterDismissal.primary?.capsule)
        val afterResolution = noticePlan(snapshot.copy(pending = emptyList(), blocked = emptyList()), settings, now)
        assertEquals("#/collie?entry=e50", afterResolution.primary?.route)
        assertNull(noticePlan(fresh, settings, now).primary)
    }

    @Test
    fun `following an active root outranks newer work and completed roots yield immediately`() {
        val followed = LeaderItem(
            "followed", state = "running", card = "e50",
            progress = LeaderProgress(observedAt = now.minusSeconds(300)),
        )
        val active = LeaderItem("active", state = "running", card = "e51", progress = LeaderProgress(observedAt = now))
        val child = LeaderItem("child", state = "running", parent = "active", card = "e52")
        val task = TaskItem("tasks/companion.md", status = "work", long = true, updatedAt = now.plusSeconds(1))
        val snapshot = fresh.copy(leaders = listOf(child, active, followed), tasks = listOf(task))
        val followedSettings = settings.copy(followedIds = setOf("followed", "child"))
        assertEquals("leader:followed", noticePlan(snapshot, followedSettings, now).primary?.key)
        val afterCompleted = snapshot.copy(leaders = listOf(child, active, followed.copy(state = "completed")))
        assertEquals("task:tasks/companion.md", noticePlan(afterCompleted, followedSettings, now).primary?.key)
        assertEquals("leader:active", noticePlan(afterCompleted.copy(tasks = emptyList()), followedSettings, now).primary?.key)
    }

    @Test
    fun `long task freshness uses the tasks response even when super refreshed`() {
        val snapshot = fresh.copy(
            tasksFetchedAt = now.minus(Duration.ofMinutes(45)),
            tasks = listOf(TaskItem("tasks/companion.md", status = "work", long = true)),
        )
        assertNull(noticePlan(snapshot, settings, now).primary)
    }

    @Test
    fun `stale snapshot turns generic and checks and Leader decisions follow Hub expiry rules`() {
        val snapshot = fresh.copy(pending = listOf(
            PendingDecision("e10", summary = "/private/review", at = now.minus(Duration.ofDays(8))),
            PendingDecision("e11", summary = "/private/check", check = true, at = now.minus(Duration.ofDays(8))),
            PendingDecision("e13", requireChoice = true, at = now.minus(Duration.ofDays(8))),
            PendingDecision("e12", at = now),
        ))
        val plan = noticePlan(snapshot, settings, now)
        assertEquals(setOf("decision:e11", "decision:e13"), plan.reminders.map { it.key }.toSet())
        assertEquals(3, plan.primary?.pendingCount)
        val staleAt = now.plus(Duration.ofMinutes(20))
        assertEquals(staleAt, plan.nextChangeAt)
        val stale = noticePlan(snapshot, settings, staleAt)
        assertEquals("Collie 活动待同步", stale.primary?.visibleCopy(staleAt)?.title)
        assertEquals("活动待同步", stale.primary?.publicCopy(staleAt)?.body)
        assertTrue(stale.reminders.isEmpty())
        val expiredAt = now.plus(Duration.ofMinutes(45))
        assertEquals(expiredAt, stale.nextChangeAt)
        val expired = noticePlan(snapshot, settings, expiredAt)
        assertNull(expired.primary)
        assertNull(expired.nextChangeAt)
    }

    @Test
    fun `known run creates segments from observed counts and tracks successful work only`() {
        val leader = LeaderItem(
            "leader", state = "running", card = "e55",
            progress = LeaderProgress(
                observedAt = now, state = "observed",
                runs = listOf(WorkflowRun("wf_review", started = 15, completed = 13, failed = 2, total = 20)),
            ),
        )
        val notice = requireNotNull(noticePlan(fresh.copy(leaders = listOf(leader)), settings, now).primary)
        val progress = requireNotNull(notice.progress)
        assertEquals(65, progress.percent)
        assertEquals(listOf(15, 5), progress.segments)
        assertEquals(listOf(15), progress.boundaryPoints)
        assertEquals(2, progress.failed)
        assertEquals("65%", notice.capsule)
        assertEquals("工作流 13 / 20 项 · 2 项失败", notice.privateCopy.body)
    }

    @Test
    fun `ambiguous partial and inconsistent work uses explicit child counts or indeterminate`() {
        val known = WorkflowRun("wf_review", completed = 13, started = 15, total = 20, failed = 2)
        fun leader(progress: LeaderProgress) = LeaderItem("leader", state = "running", progress = progress)
        val sources = listOf(
            LeaderProgress(runs = listOf(known.copy(partial = true))),
            LeaderProgress(runs = listOf(known.copy(total = null))),
            LeaderProgress(runs = listOf(known.copy(failed = 3))),
            LeaderProgress(runs = listOf(known, known.copy(id = "wf_followup"))),
            LeaderProgress(runs = listOf(known), state = "binding"),
        )
        for (source in sources) {
            assertNull(measuredProgress(leader(source)))
            val children = measuredProgress(leader(source).copy(children = ChildCounts(2, 5)))
            assertEquals(ProgressUnit.ChildSessions, children?.unit)
            assertEquals("子会话 2 / 5", children?.summary)
        }
        val current = LeaderProgress(runs = listOf(known.copy(state = "completed"), known.copy(id = "wf_next")))
        assertEquals(13, measuredProgress(leader(current))?.completed)
    }

    @Test
    fun `lock screen copy is built from generic state and counts only`() {
        val pending = PendingDecision("e89", task = "/private/feature", summary = "PR #883 · sh launch --secret")
        val terminal = BlockedPane("root-pane", title = "Private terminal", summary = "Conversation body")
        val leader = LeaderItem("leader", title = "Private work", note = "Internal instruction", state = "running")
        val subjects = listOf(
            fresh.copy(pending = listOf(pending)),
            fresh.copy(blocked = listOf(terminal)),
            fresh.copy(leaders = listOf(leader)),
        )
        val public = subjects.map { requireNotNull(noticePlan(it, settings, now).primary).publicCopy(now) }
        assertEquals(listOf("1 项待确认", "有会话待确认", "有任务正在进行"), public.map { it.body })
        assertTrue(public.all { it.title == "Collie" })
        assertFalse(public.any { it.body.contains("#") || it.body.contains("/") || it.body.contains("--") })
    }

    @Test
    fun `reminders work independently of the live setting`() {
        val snapshot = fresh.copy(pending = listOf(PendingDecision("e41")))
        val remindersOnly = noticePlan(snapshot, settings.copy(liveEnabled = false), now)
        assertNull(remindersOnly.primary)
        assertEquals(listOf("decision:e41"), remindersOnly.reminders.map { it.key })
        val liveOnly = noticePlan(snapshot, settings.copy(remindersEnabled = false), now)
        assertEquals("decision:e41", liveOnly.primary?.key)
        assertTrue(liveOnly.reminders.isEmpty())
    }
}
