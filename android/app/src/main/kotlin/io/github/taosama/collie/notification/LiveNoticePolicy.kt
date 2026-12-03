package io.github.taosama.collie.notification

import io.github.taosama.collie.data.Dashboard
import io.github.taosama.collie.data.LeaderItem
import io.github.taosama.collie.data.WorkflowRun
import io.github.taosama.collie.ui.Routes
import java.time.Duration
import java.time.Instant

data class NotificationSettings(
    val liveEnabled: Boolean = true,
    val remindersEnabled: Boolean = true,
    val followedIds: Set<String> = emptySet(),
)

internal val noticeFreshness = Duration.ofMinutes(20)
private val noticeLifetime = Duration.ofMinutes(45)
private const val MAX_REMINDERS = 8
private const val MAX_CAPSULE_COUNT = 99

private val terminalWorkflowStates = setOf("completed", "failed", "cancelled", "canceled")

internal enum class NoticeKind {
    Decision, Terminal, Leader, Task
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

    val summary: String
        get() = when (unit) {
            ProgressUnit.WorkItems -> "工作流 $completed / $total 项"
            ProgressUnit.ChildSessions -> "子会话 $completed / $total"
        } + if (failed > 0) " · $failed 项失败" else ""
}

internal data class NoticeCopy(val title: String, val body: String)

internal data class Notice(
    val key: String,
    val kind: NoticeKind,
    val route: String,
    val privateCopy: NoticeCopy,
    val capsule: String,
    val fetchedAt: Instant,
    val updatedAt: Instant?,
    val endsAt: Instant = fetchedAt.plus(noticeLifetime),
    val progress: MeasuredProgress? = null,
    val followed: Boolean = false,
    val pendingCount: Int = 1,
) {
    val freshUntil: Instant get() = minOf(endsAt, fetchedAt.plus(noticeFreshness))

    fun isStale(now: Instant): Boolean = !now.isBefore(freshUntil)

    fun publicCopy(now: Instant): NoticeCopy = NoticeCopy(
        title = "Collie",
        body = when {
            isStale(now) -> "活动待同步"
            kind == NoticeKind.Decision -> "$pendingCount 项待确认"
            kind == NoticeKind.Terminal -> "有会话待确认"
            else -> "有任务正在进行"
        },
    )

    fun visibleCopy(now: Instant): NoticeCopy = if (isStale(now)) {
        NoticeCopy("Collie 活动待同步", "打开 Collie 查看最新状态")
    } else {
        privateCopy
    }
}

internal data class NoticePlan(
    val primary: Notice?,
    val reminders: List<Notice>,
    val nextChangeAt: Instant?,
)

internal fun measuredProgress(leader: LeaderItem): MeasuredProgress? {
    val progress = leader.progress
    if (progress != null && progress.state in setOf("", "observed")) {
        // Only one running workflow is unambiguous. A single terminal workflow is
        // also useful when its parent session is still running. Never add runs:
        // multiple workflow invocations can include overlapping work.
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

    // The native API supplies counts, not the actual workflow phases. The
    // boundary is the observed started count; tracker position counts successes.
    val segments = if (started in 1 until count) listOf(started, count - started) else listOf(count)
    return MeasuredProgress(completed, count, segments, failed, ProgressUnit.WorkItems)
}

internal fun noticePlan(
    snapshot: Dashboard,
    settings: NotificationSettings,
    now: Instant,
    isDismissed: (String) -> Boolean = { false },
): NoticePlan {
    val openNeeds = (snapshot.decisions() + snapshot.terminals())
        .filter { now.isBefore(it.endsAt) }
    val needs = openNeeds
        .filterNot { isDismissed(it.key) }
        .sortedWith(compareBy<Notice> { it.kind }.thenByDescending { it.updatedAt })
    val primary = if (settings.liveEnabled) {
        val candidate = needs.firstOrNull() ?: snapshot.activeNotices(settings.followedIds)
            .filter { now.isBefore(it.endsAt) }
            .filterNot { isDismissed(it.key) }
            .maxWithOrNull(compareBy<Notice> { it.followed }.thenBy { it.updatedAt })
        if (candidate?.kind == NoticeKind.Decision) {
            val count = openNeeds.count { it.kind == NoticeKind.Decision }
            candidate.copy(
                privateCopy = candidate.privateCopy.copy(title = "$count 项待确认"),
                capsule = if (count > MAX_CAPSULE_COUNT) "99+审" else "${count}待审",
                pendingCount = count,
            )
        } else {
            candidate
        }
    } else {
        null
    }
    val reminders = if (settings.remindersEnabled) {
        needs.filter { it.key != primary?.key && !it.isStale(now) }.take(MAX_REMINDERS)
    } else {
        emptyList()
    }
    val nextChange = buildList {
        if (primary != null) {
            add(primary.endsAt)
            add(primary.freshUntil)
            if (primary.kind == NoticeKind.Decision) {
                addAll(openNeeds.filter { it.kind == NoticeKind.Decision }.map(Notice::endsAt))
            }
        }
        addAll(reminders.map(Notice::freshUntil))
    }.filter { now.isBefore(it) }.minOrNull()
    return NoticePlan(primary, reminders, nextChange)
}

private fun Dashboard.decisions(): List<Notice> {
    val fetched = pendingFetchedAt ?: return emptyList()
    return pending.mapNotNull { item ->
        val route = Routes.decision(item.id) ?: return@mapNotNull null
        val expiry = minOf(fetched.plus(noticeLifetime), item.expiresAt ?: Instant.MAX)
        Notice(
            key = "decision:${item.id}",
            kind = NoticeKind.Decision,
            route = route,
            privateCopy = NoticeCopy(
                if (item.check) "待查看" else "待你确认",
                item.summary.oneLine(24).ifBlank { "打开 Collie 查看待答事项" },
            ),
            capsule = "1待审",
            fetchedAt = fetched,
            updatedAt = item.at,
            endsAt = expiry,
        )
    }
}

private fun Dashboard.terminals(): List<Notice> {
    val fetched = stateFetchedAt ?: return emptyList()
    return blocked.mapNotNull { pane ->
        val route = Routes.paneDecision(pane.id) ?: return@mapNotNull null
        Notice(
            key = "terminal:${pane.id}:${pane.sig}",
            kind = NoticeKind.Terminal,
            route = route,
            privateCopy = NoticeCopy(
                pane.title.oneLine(18).ifBlank { "终端待确认" },
                pane.summary.oneLine(24).ifBlank { "打开 Collie 查看会话" },
            ),
            capsule = "卡确认",
            fetchedAt = fetched,
            updatedAt = pane.at,
        )
    }
}

private fun Dashboard.activeNotices(followed: Set<String>): List<Notice> {
    val activeLeaders = pendingFetchedAt?.let { fetched ->
        leaders.asSequence()
            .filter { it.parent.isBlank() && it.active && it.state != "waiting_human" }
            .map { leader ->
                val progress = measuredProgress(leader)
                Notice(
                    key = "leader:${leader.id}",
                    kind = NoticeKind.Leader,
                    route = Routes.entry(leader.card) ?: Routes.pane(leader.pane) ?: Routes.home(),
                    privateCopy = NoticeCopy(
                        leader.title.oneLine(18).ifBlank { "Leader 任务" },
                        (progress?.summary ?: leader.note).oneLine(24).ifBlank { leader.statusSummary() },
                    ),
                    capsule = when {
                        progress?.unit != ProgressUnit.WorkItems -> "长任务"
                        progress.percent < 10 -> "进度${progress.percent}%"
                        else -> "${progress.percent}%"
                    },
                    fetchedAt = fetched,
                    updatedAt = leader.progress?.observedAt,
                    progress = progress,
                    followed = leader.id in followed,
                )
            }.toList()
    }.orEmpty()

    val activeTasks = tasksFetchedAt?.let { fetched ->
        tasks.asSequence()
            .filter { it.long && it.status == "work" }
            .mapNotNull { task ->
                val route = Routes.task(task.path) ?: return@mapNotNull null
                Notice(
                    key = "task:${task.path}",
                    kind = NoticeKind.Task,
                    route = route,
                    privateCopy = NoticeCopy(
                        task.title.oneLine(18).ifBlank { "长任务运行中" },
                        task.summary.oneLine(24).ifBlank { "任务运行中" },
                    ),
                    capsule = "长任务",
                    fetchedAt = fetched,
                    updatedAt = task.updatedAt,
                    followed = task.path in followed,
                )
            }.toList()
    }.orEmpty()
    return activeLeaders + activeTasks
}

private fun LeaderItem.statusSummary(): String = when (state) {
    "creating", "booting" -> "任务正在启动"
    "ready" -> "等待会话就绪"
    "activating" -> "正在核对启动状态"
    "uncertain" -> "待核实任务状态"
    else -> "任务运行中"
}

private val inlineWhitespace = Regex("[\\p{C}\\p{Z}\\s]+")

private fun String.oneLine(limit: Int): String {
    val line = replace(inlineWhitespace, " ").trim()
    if (line.codePointCount(0, line.length) <= limit) return line
    return line.substring(0, line.offsetByCodePoints(0, limit - 1)) + "…"
}
