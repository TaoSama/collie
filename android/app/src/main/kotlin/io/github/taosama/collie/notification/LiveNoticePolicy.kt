package io.github.taosama.collie.notification

import io.github.taosama.collie.data.Dashboard
import io.github.taosama.collie.data.LeaderItem
import io.github.taosama.collie.data.PendingDecision
import io.github.taosama.collie.data.WorkflowRun
import io.github.taosama.collie.data.activeBlocked
import io.github.taosama.collie.data.activeLeaders
import io.github.taosama.collie.data.activeTasks
import io.github.taosama.collie.ui.Routes
import java.time.Duration
import java.time.Instant

data class NotificationSettings(
    val liveEnabled: Boolean = true,
    val remindersEnabled: Boolean = true,
    // Ongoing four-counter bar backed by a special-use foreground service that keeps the SSE connection alive.
    val keepAliveEnabled: Boolean = true,
)

internal val noticeFreshness = Duration.ofMinutes(20)
private const val MAX_REMINDERS = 8

private val terminalWorkflowStates = setOf("completed", "failed", "cancelled", "canceled")

internal enum class NoticeKind {
    Decision, Session, Workflow, LongTask, Running;

    val requiresAttention: Boolean get() = this == Decision || this == Session
}

internal enum class ProgressUnit {
    WorkItems, ChildSessions
}

internal data class MeasuredProgress(
    val completed: Int,
    val total: Int,
    val segments: List<Int>,
    val failed: Int,
    val unit: ProgressUnit,
) {
    val boundaryPoints: List<Int>
        get() = segments.runningFold(0, Int::plus).drop(1).dropLast(1)

    val percent: Int
        get() = (completed.toLong() * 100 / total).toInt()
}

internal data class Notice(
    val key: String,
    val kind: NoticeKind,
    val route: String,
    val fetchedAt: Instant,
    val updatedAt: Instant?,
    val title: String,
    val summary: String,
    val progress: MeasuredProgress? = null,
    val pending: PendingDecision? = null,
    val leaderState: String? = null,
    val count: Int = 1,
) {
    val freshUntil: Instant get() = fetchedAt.plus(noticeFreshness)

    fun isStale(now: Instant): Boolean = !now.isBefore(freshUntil)
}

private val byUpdatedAt = compareBy(Notice::updatedAt)

internal data class NoticePlan(
    val primary: Notice?,
    val reminders: List<Notice>,
    val nextChangeAt: Instant?,
    val canWithdrawPrimary: Boolean,
)

internal fun measuredProgress(leader: LeaderItem): MeasuredProgress? {
    val progress = leader.progress
    if (progress != null && progress.state in setOf("", "observed")) {
        // Multiple invocations can overlap. Use a single observed run with a known total.
        val current = progress.runs.singleOrNull()
            ?: progress.runs.filter { it.state !in terminalWorkflowStates }.singleOrNull()
        current?.measured()?.let { return it }
    }
    val children = leader.children ?: return null
    if (children.total <= 0 || children.completed !in 0..children.total) return null
    return MeasuredProgress(
        children.completed, children.total, listOf(children.total), 0, ProgressUnit.ChildSessions,
    )
}

private fun WorkflowRun.measured(): MeasuredProgress? {
    val count = total ?: return null
    if (partial || count <= 0 || started !in 0..count || failed !in 0..started ||
        completed !in 0..(started - failed)
    ) return null

    // The started count is an observed boundary. The tracker counts successes.
    val segments = if (started in 1 until count) listOf(started, count - started) else listOf(count)
    return MeasuredProgress(completed, count, segments, failed, ProgressUnit.WorkItems)
}

internal fun noticePlan(
    snapshot: Dashboard,
    settings: NotificationSettings,
    now: Instant,
    isReminderDismissed: (String) -> Boolean = { false },
): NoticePlan {
    val needs = (snapshot.decisions() + snapshot.sessions()).sortedWith(byUpdatedAt.reversed())
    val primary = if (settings.liveEnabled) {
        needs.firstOrNull()?.copy(count = needs.size) ?: snapshot.runningNotice()
    } else {
        null
    }
    val reminders = if (settings.remindersEnabled) {
        needs.asSequence()
            .filter { !it.isStale(now) && !isReminderDismissed(it.key) }
            .take(MAX_REMINDERS)
            .toList()
    } else {
        emptyList()
    }
    val nextChange = (listOfNotNull(primary?.freshUntil) + reminders.map(Notice::freshUntil))
        .filter { now.isBefore(it) }
        .minOrNull()
    val hasActivitySamples = snapshot.pendingFetchedAt != null && snapshot.stateFetchedAt != null &&
        snapshot.tasksFetchedAt != null
    return NoticePlan(primary, reminders, nextChange, canWithdrawPrimary = !settings.liveEnabled || hasActivitySamples)
}

private fun Dashboard.decisions(): List<Notice> {
    val fetched = pendingFetchedAt ?: return emptyList()
    return pending.mapNotNull { item ->
        val route = Routes.decision(item.id) ?: return@mapNotNull null
        Notice(
            key = "decision:${item.id}",
            kind = NoticeKind.Decision,
            route = route,
            fetchedAt = fetched,
            updatedAt = item.at,
            // Crisp island-style headline from the summary lead, falling back to the task title.
            title = decisionHeadline(item.summary, item.taskTitle, item.task),
            summary = item.summary,
            pending = item,
        )
    }
}

private fun Dashboard.sessions(): List<Notice> {
    val fetched = stateFetchedAt ?: return emptyList()
    return activeBlocked.mapNotNull { pane ->
        val route = Routes.paneDecision(pane.id) ?: return@mapNotNull null
        Notice(
            key = "terminal:${pane.id}:${pane.sig}",
            kind = NoticeKind.Session,
            route = route,
            fetchedAt = fetched,
            updatedAt = pane.at,
            title = pane.displayTitle,
            summary = pane.summary,
        )
    }
}

private fun Dashboard.runningNotice(): Notice? {
    val leaders = pendingFetchedAt?.let { fetched ->
        activeLeaders.filter { it.state != "waiting_human" }.map { leader ->
            val progress = measuredProgress(leader)
            leader.taskPath to Notice(
                key = "leader:${leader.id}",
                kind = if (progress == null) NoticeKind.Running else NoticeKind.Workflow,
                route = Routes.entry(leader.card) ?: Routes.pane(leader.pane) ?: Routes.home(),
                fetchedAt = fetched,
                updatedAt = leader.updatedAt ?: leader.progress?.observedAt,
                title = leader.title,
                summary = leader.note,
                progress = progress,
                leaderState = leader.state,
            )
        }
    }.orEmpty()
    leaders.map { it.second }.filter { it.kind == NoticeKind.Workflow }
        .maxWithOrNull(byUpdatedAt)?.let { return it }

    val tasks = tasksFetchedAt?.let { fetched ->
        activeTasks.map { task ->
            Notice(
                key = "task:${task.path}",
                kind = if (task.long) NoticeKind.LongTask else NoticeKind.Running,
                route = Routes.task(task.path) ?: Routes.pane(task.pane) ?: Routes.home(),
                fetchedAt = task.statusFetchedAt ?: fetched,
                updatedAt = task.updatedAt,
                title = task.title,
                summary = task.summary,
            )
        }
    }.orEmpty()
    tasks.filter { it.kind == NoticeKind.LongTask }.maxWithOrNull(byUpdatedAt)?.let { return it }

    val activeTaskKeys = tasks.mapTo(hashSetOf(), Notice::key)
    val running = tasks + leaders.filterNot { (path, _) -> "task:$path" in activeTaskKeys }.map { it.second }
    return running.maxWithOrNull(byUpdatedAt)?.copy(count = running.size)
}
