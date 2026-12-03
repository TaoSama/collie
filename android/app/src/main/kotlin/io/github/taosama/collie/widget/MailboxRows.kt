package io.github.taosama.collie.widget

import io.github.taosama.collie.data.Dashboard
import io.github.taosama.collie.data.LeaderItem
import io.github.taosama.collie.data.TaskItem
import io.github.taosama.collie.ui.Routes
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

internal data class MailboxRow(
    val module: WidgetModule,
    val title: String,
    val summary: String,
    val route: String,
    val taskPath: String = "",
    val machineId: String = "",
    val checkId: String? = null,
)

internal data class MailboxRows(
    val pendingCount: Int,
    val selected: List<MailboxRow>,
)

internal fun Dashboard.mailboxRows(
    config: WidgetConfig,
    size: WidgetSize,
    scale: Float,
    scope: String?,
): MailboxRows {
    val rows = buildList {
        for (module in WidgetModule.entries.filter { it in config.modules }) {
            addAll(rowsFor(module, config.filter, scope))
        }
    }.filter { it.module in config.modules && config.filter.accepts(it.module, scope, it.taskPath, it.machineId) }
    val priority = if (size.showCategories) {
        val primary = rows.filter { it.module.category == config.category }
        if (size == WidgetSize.WIDE_TALL && config.category == WidgetCategory.DECISIONS) {
            primary + rows.filter { it.module.category != WidgetCategory.DECISIONS }
        } else {
            primary
        }
    } else {
        rows
    }
    return MailboxRows(
        pendingCount = rows.count { it.module == WidgetModule.PENDING },
        selected = priority.take(size.rowLimit(config.density, scale)),
    )
}

private fun Dashboard.rowsFor(module: WidgetModule, filter: WidgetFilter, scope: String?): List<MailboxRow> =
    when (module) {
        WidgetModule.PENDING -> pending.mapNotNull { item ->
            Routes.decision(item.id)?.let { route ->
                MailboxRow(
                    module, item.task.ifBlank { if (item.canAcknowledge) "已看确认" else "待你确认" },
                    item.summary, route, item.taskPath, item.machineId, item.id.takeIf { item.canAcknowledge },
                )
            }
        }
        WidgetModule.BLOCKED -> blocked.mapNotNull { item ->
            val route = Routes.paneDecision(item.id).takeIf { item.sig.isNotBlank() }
                ?: Routes.pane(item.id)
            route?.let {
                MailboxRow(
                    module, item.title.ifBlank { module.label },
                    item.summary.ifBlank { item.machineName.ifBlank { "打开会话" } },
                    it, item.taskPath, item.machineId,
                )
            }
        }
        WidgetModule.TASKS -> tasks.map { task ->
            val machine = task.machineIds.firstOrNull { filter.matches(scope, it) } ?: task.machineId
            val delivery = Routes.delivery(task.path).takeIf { task.delivery?.summary?.isNotBlank() == true }
            MailboxRow(
                module, task.title.ifBlank { module.label }, task.widgetSummary(),
                delivery ?: Routes.task(task.path) ?: Routes.home(), task.path, machine,
            )
        }
        WidgetModule.LEADER -> leaders.filter { it.parent.isBlank() }.map { leader ->
            MailboxRow(
                module, leader.title.ifBlank { module.label }, leader.widgetSummary(),
                Routes.entry(leader.decision.ifBlank { leader.card }) ?: Routes.pane(leader.pane) ?: Routes.home(),
                leader.taskPath, leader.machineId,
            )
        }
        WidgetModule.INBOX -> inbox.filter { it.unread > 0 || it.atMe }.map { item ->
            val label = when {
                item.atMe && item.unread > 0 -> "@我 · ${item.unread} 条"
                item.atMe -> "@我"
                else -> "${item.unread} 条未读"
            }
            MailboxRow(
                module, "${item.name} · $label", item.preview,
                Routes.inbox(item.channel, item.chat) ?: Routes.inbox(),
            )
        }
        WidgetModule.COMPLETED -> completed.take(1).map { item ->
            val route = if (workbenchEnabled && completed.size > 1) Routes.completed() else Routes.task(item.path)
            MailboxRow(module, "今日完成 · ${completed.size}", item.title, route ?: Routes.home(), item.path)
        }
        WidgetModule.NODES -> if (filter.type == WidgetFilterType.MACHINE) {
            nodes.filter { filter.matches(scope, it.id) }.map { node ->
                val summary = if (node.online) "在线 · ${node.sessions} 个会话" else "离线"
                MailboxRow(module, node.name, summary, Routes.devices(), machineId = node.id)
            }
        } else if (nodes.isNotEmpty()) {
            val offline = nodes.filterNot { it.online }
            listOf(
                MailboxRow(
                    module, "${nodes.size - offline.size} / ${nodes.size} 台在线",
                    offline.firstOrNull()?.let { "${it.name} 离线" } ?: "节点在线",
                    Routes.devices(),
                ),
            )
        } else {
            emptyList()
        }
        WidgetModule.TIMERS -> timers.filter { it.enabled }.take(1).map { item ->
            val time = item.nextRun?.let { shortClock(it) }
            MailboxRow(module, time?.let { "$it 定时" } ?: module.label, item.text, Routes.timers())
        }
    }

private fun TaskItem.widgetSummary(): String {
    val statusText = when (status) {
        "wait" -> "等你"
        "work" -> "在做"
        "ship" -> "待上线"
        "review" -> "待评审"
        "offline" -> "离线"
        "stalled" -> "待跟进"
        else -> "空闲"
    }
    val detail = delivery?.summary.orEmpty().ifBlank { summary }
    return if (detail.isNotBlank()) "$statusText · $detail" else statusText
}

private fun LeaderItem.widgetSummary(): String {
    val knownRun = progress?.takeIf { it.state == "observed" }?.runs?.singleOrNull()?.takeIf {
        val total = it.total
        total != null && total > 0 && it.completed in 0..total && it.failed in 0..(total - it.completed) && !it.partial
    }
    if (knownRun != null) {
        val failed = if (knownRun.failed > 0) " · ${knownRun.failed} 项失败" else ""
        return "${knownRun.completed} / ${knownRun.total} 项$failed"
    }
    return children?.takeIf { it.total > 0 && it.completed in 0..it.total }
        ?.let { "${it.completed} / ${it.total} 个子会话" } ?: note.ifBlank { "查看工作流" }
}

private val clockFormat = DateTimeFormatter.ofPattern("HH:mm")
private val datedClockFormat = DateTimeFormatter.ofPattern("MM-dd HH:mm")

internal fun shortClock(instant: Instant, now: Instant = Instant.now()): String {
    val zone = ZoneId.systemDefault()
    val time = instant.atZone(zone)
    val pattern = if (time.toLocalDate() == now.atZone(zone).toLocalDate()) clockFormat else datedClockFormat
    return pattern.format(time)
}
