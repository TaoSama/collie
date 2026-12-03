package io.github.taosama.collie.notification

import io.github.taosama.collie.R
import io.github.taosama.collie.data.BlockedPane
import io.github.taosama.collie.data.ChildCounts
import io.github.taosama.collie.data.Dashboard
import io.github.taosama.collie.data.LeaderItem
import io.github.taosama.collie.data.LeaderProgress
import io.github.taosama.collie.data.PendingDecision
import io.github.taosama.collie.data.TaskItem
import io.github.taosama.collie.data.WorkflowRun
import java.io.File
import java.time.Duration
import java.time.Instant
import java.util.Locale
import javax.xml.parsers.DocumentBuilderFactory
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.w3c.dom.Element

class LiveNoticePolicyTest {
    private val now = Instant.parse("2026-12-03T09:06:00Z")
    private val settings = NotificationSettings()
    private val fresh = Dashboard(pendingFetchedAt = now, stateFetchedAt = now, tasksFetchedAt = now)

    @Test
    fun `most recent decision or session takes precedence and both contribute to count`() {
        val snapshot = fresh.copy(
            pending = listOf(
                PendingDecision("e42", summary = "核对结果", at = now.minusSeconds(30), check = true),
                PendingDecision("e41", at = now.minusSeconds(60)),
            ),
            blocked = listOf(BlockedPane("pane@node", sig = "current", at = now)),
            leaders = listOf(workflow("flow", 3, 5)),
            tasks = listOf(TaskItem("tasks/current.md", status = "work", updatedAt = now)),
        )
        val plan = noticePlan(snapshot, settings, now)
        assertEquals("#/d/pane/pane%40node", plan.primary?.route)
        assertEquals(3, plan.primary?.count)
        assertEquals(listOf("#/d/pane/pane%40node", "#/d/e42", "#/d/e41"), plan.reminders.map { it.route })
        assertEquals(
            "decision:e42",
            noticePlan(snapshot.copy(blocked = emptyList()), settings, now).primary?.key,
        )
        assertEquals(
            "e42",
            noticePlan(snapshot.copy(blocked = emptyList()), settings, now).primary?.pending?.id,
        )
    }

    @Test
    fun `dismissed ordinary reminder leaves the automatic activity and its count`() {
        val snapshot = fresh.copy(pending = listOf(PendingDecision("e41")))
        val plan = noticePlan(snapshot, settings, now) { it == "decision:e41" }
        assertEquals("decision:e41", plan.primary?.key)
        assertTrue(plan.reminders.isEmpty())
    }

    @Test
    fun `newest measured workflow outranks long tasks then newest ordinary task takes over`() {
        val olderFlow = workflow("older", 1, 3, now.minusSeconds(50))
        val newestFlow = workflow("newest", 3, 5, now.minusSeconds(30))
        val child = workflow("child", 3, 5).copy(parent = "newest")
        val completed = workflow("complete", 5, 5).copy(state = "completed")
        val oldLong = TaskItem("tasks/old-long.md", status = "work", long = true, updatedAt = now.minusSeconds(20))
        val newLong = TaskItem("tasks/long.md", status = "work", long = true, updatedAt = now.minusSeconds(10))
        val older = TaskItem("tasks/older.md", status = "work", updatedAt = now.minusSeconds(4))
        val newer = TaskItem("tasks/latest.md", status = "work", updatedAt = now)
        val waiting = TaskItem("tasks/wait.md", status = "wait", long = true, updatedAt = now)
        val all = fresh.copy(
            leaders = listOf(olderFlow, child, newestFlow, completed),
            tasks = listOf(older, newLong, oldLong, newer, waiting),
        )
        val workflow = requireNotNull(noticePlan(all, settings, now).primary)
        assertEquals("leader:newest", workflow.key)
        assertEquals(NoticeKind.Workflow, workflow.kind)
        val tasksOnly = all.copy(leaders = listOf(completed, child))
        val long = requireNotNull(noticePlan(tasksOnly, settings, now).primary)
        assertEquals("task:tasks/long.md", long.key)
        assertEquals(NoticeKind.LongTask, long.kind)
        val ordinary = tasksOnly.copy(tasks = listOf(older, newer, waiting))
        val running = requireNotNull(noticePlan(ordinary, settings, now).primary)
        assertEquals("task:tasks/latest.md", running.key)
        assertEquals(NoticeKind.Running, running.kind)
        assertEquals(2, running.count)
        assertNull(noticePlan(ordinary.copy(tasks = listOf(waiting)), settings, now).primary)
    }

    @Test
    fun `unmeasured active workflow has running state and shares one title with its bound task`() {
        val leader = LeaderItem("root", state = "running")
        val snapshot = fresh.copy(leaders = listOf(leader))
        val byItself = requireNotNull(noticePlan(snapshot, settings, now).primary)
        assertEquals("leader:root", byItself.key)
        assertEquals(NoticeKind.Running, byItself.kind)
        val task = TaskItem("tasks/current.md", status = "work")
        val bound = snapshot.copy(leaders = listOf(leader.copy(taskPath = task.path)), tasks = listOf(task))
        assertEquals(1, noticePlan(bound, settings, now).primary?.count)
    }

    @Test
    fun `latest snapshots renew the live activity and offline state remains past former hard expiry`() {
        val task = TaskItem("tasks/companion.md", status = "work", long = true, updatedAt = now)
        val snapshot = fresh.copy(tasks = listOf(task))
        val later = now.plus(Duration.ofMinutes(46))
        val stale = noticePlan(snapshot, settings, later)
        assertEquals("task:tasks/companion.md", stale.primary?.key)
        assertEquals(true, stale.primary?.isStale(later))
        assertNull(stale.nextChangeAt)

        val renewedSnapshot = snapshot.copy(tasksFetchedAt = later)
        val renewed = noticePlan(renewedSnapshot, settings, later)
        assertEquals(stale.primary?.key, renewed.primary?.key)
        assertEquals(false, renewed.primary?.isStale(later))
        assertEquals(later.plus(noticeFreshness), renewed.nextChangeAt)
        assertNull(noticePlan(renewedSnapshot.copy(tasks = emptyList()), settings, later).primary)
    }

    @Test
    fun `a fresh memory response cannot renew older worker activity`() {
        val task = TaskItem(
            "tasks/companion.md", status = "work", statusFetchedAt = now.minus(noticeFreshness),
        )
        val plan = noticePlan(fresh.copy(tasks = listOf(task)), settings, now)
        assertEquals(NoticeKind.Running, plan.primary?.kind)
        assertEquals(true, plan.primary?.isStale(now))
        assertNull(plan.nextChangeAt)
    }

    @Test
    fun `stale attention stays redacted until server confirms it cleared`() {
        val at = now.minus(Duration.ofDays(7)).plusSeconds(60)
        val snapshot = fresh.copy(pending = listOf(PendingDecision("e12", at = at, options = listOf("答复"))))
        val plan = noticePlan(snapshot, settings, now)
        assertEquals(now.plus(noticeFreshness), plan.nextChangeAt)
        assertEquals(false, plan.primary?.isStale(now.plusSeconds(61)))
        val staleAt = now.plus(Duration.ofMinutes(46))
        val stale = noticePlan(snapshot, settings, staleAt)
        val notice = requireNotNull(stale.primary)
        assertEquals("decision:e12", notice.key)
        assertTrue(notice.isStale(staleAt))
        assertEquals(NoticeText.Resource(R.string.notification_stale_title), notice.visibleCopy(true).title)
        assertEquals(NoticeText.Resource(R.string.notification_stale_short_description), notice.publicCopy(true).body)
        assertTrue(stale.reminders.isEmpty())
        assertNull(stale.nextChangeAt)
        assertNull(noticePlan(snapshot.copy(pendingFetchedAt = staleAt, pending = emptyList()), settings, staleAt).primary)
    }

    @Test
    fun `missing samples after restart cannot withdraw an existing activity`() {
        val unknown = fresh.copy(stateFetchedAt = null, tasksFetchedAt = null)
        assertFalse(noticePlan(unknown, settings, now).canWithdrawPrimary)
        assertTrue(noticePlan(unknown, settings.copy(liveEnabled = false), now).canWithdrawPrimary)
        assertTrue(noticePlan(fresh, settings, now).canWithdrawPrimary)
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
        assertEquals(
            NoticeText.Resource(R.string.notification_workflow_progress_failed, listOf(13, 20, 2)),
            notice.visibleCopy(false).body,
        )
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
            assertEquals(2, children?.completed)
            assertEquals(5, children?.total)
        }
        val current = LeaderProgress(runs = listOf(known.copy(state = "completed"), known.copy(id = "wf_next")))
        assertEquals(13, measuredProgress(leader(current))?.completed)
    }

    @Test
    fun `private card uses task title and summary while lock screen copy stays generic`() {
        val pending = PendingDecision(
            "e89", task = "worker", taskTitle = "页面构建", summary = "核对结果",
        )
        val terminal = BlockedPane("root-pane", title = "Private terminal", summary = "Conversation body")
        val task = TaskItem("tasks/secret.md", title = "Private work", summary = "Internal instruction", status = "work")
        val subjects = listOf(
            fresh.copy(pending = listOf(pending)),
            fresh.copy(blocked = listOf(terminal)),
            fresh.copy(tasks = listOf(task)),
        ).map { requireNotNull(noticePlan(it, settings, now).primary) }
        val private = subjects.first().visibleCopy(false)
        assertEquals(NoticeText.Literal("页面构建"), private.title)
        assertEquals(NoticeText.Literal("核对结果"), private.body)
        val public = subjects.map { it.publicCopy(false) }
        assertEquals(
            listOf(
                NoticeText.Resource(R.string.notification_public_attention, listOf(1)),
                NoticeText.Resource(R.string.notification_public_session),
                NoticeText.Resource(R.string.notification_public_running),
            ),
            public.map { it.body },
        )
        assertTrue(public.all { it.title == NoticeText.Resource(R.string.notification_brand) })
    }

    @Test
    fun `ordinary reminder alerts independently even when the live activity shows the same single decision`() {
        val snapshot = fresh.copy(pending = listOf(PendingDecision("e41")))
        val both = noticePlan(snapshot, settings, now)
        assertEquals("decision:e41", both.primary?.key)
        assertEquals("decision:e41", both.reminders.single().key)

        val remindersOnly = noticePlan(snapshot, settings.copy(liveEnabled = false), now)
        assertNull(remindersOnly.primary)
        assertEquals("decision:e41", remindersOnly.reminders.single().key)

        val liveOnly = noticePlan(snapshot, settings.copy(remindersEnabled = false), now)
        assertEquals("decision:e41", liveOnly.primary?.key)
        assertTrue(liveOnly.reminders.isEmpty())
    }

    @Test
    fun `short critical text is meaningful at single and multiple counts and fits seven characters`() {
        val one = Notice("key", NoticeKind.Decision, "#/collie", now, now, "", "")
        val session = one.copy(kind = NoticeKind.Session)
        val running = one.copy(kind = NoticeKind.Running)
        val measured = one.copy(kind = NoticeKind.Workflow, progress = measuredProgress(workflow("flow", 3, 5)))
        val cases = listOf(
            one.shortCriticalText(false) to "1待确认",
            session.shortCriticalText(false) to "会话确认",
            session.copy(count = 2).shortCriticalText(false) to "2待确认",
            one.copy(count = 120).shortCriticalText(false) to "99+待确认",
            running.shortCriticalText(false) to "运行中",
            running.copy(count = 2).shortCriticalText(false) to "运行·2",
            running.copy(count = 120).shortCriticalText(false) to "运行·99+",
            one.copy(kind = NoticeKind.LongTask).shortCriticalText(false) to "长任务",
            measured.shortCriticalText(false) to "3/5",
            measured.copy(progress = measuredProgress(workflow("wide", 3000, 5000))).shortCriticalText(false) to "60%",
            one.shortCriticalText(true) to "待同步",
        )
        for ((resource, expected) in cases) {
            val actual = format(resource)
            assertEquals(expected, actual)
            assertFalse(actual.isBlank())
            assertTrue(actual.length <= 7)
        }
    }

    private fun workflow(id: String, completed: Int, total: Int, updatedAt: Instant = now) = LeaderItem(
        id, state = "running", updatedAt = updatedAt,
        progress = LeaderProgress(
            observedAt = updatedAt, state = "observed",
            runs = listOf(WorkflowRun(id, started = completed, completed = completed, total = total)),
        ),
    )

    private val strings by lazy {
        val file = File("src/main/res/values/strings_notification.xml")
        val xml = DocumentBuilderFactory.newInstance().newDocumentBuilder().parse(file)
        xml.getElementsByTagName("string").let { strings ->
            (0 until strings.length).associate { index ->
                val entry = strings.item(index) as Element
                entry.getAttribute("name") to entry.textContent
            }
        }
    }

    private fun format(text: NoticeText.Resource): String {
        val name = R.string::class.java.fields.single { it.getInt(null) == text.id }.name
        return String.format(Locale.ROOT, strings.getValue(name), *text.args.toTypedArray())
    }
}
