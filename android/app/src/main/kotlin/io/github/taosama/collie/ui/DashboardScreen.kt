package io.github.taosama.collie.ui

import android.text.format.DateUtils
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.taosama.collie.R
import io.github.taosama.collie.sync.CompanionState
import io.github.taosama.collie.sync.SyncStatus
import java.time.Instant

private const val PREVIEW_ROWS = 5

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun DashboardScreen(
    state: CompanionState,
    onSync: () -> Unit,
    onRoute: (String) -> Unit,
    showPermissionSetup: Boolean,
    onPermissionSetup: () -> Unit,
) {
    val data = state.dashboard
    LazyColumn(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        item("status") {
            Column(
                Modifier.padding(horizontal = PagePadding, vertical = 20.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                ConnectionBadge(state.status)
                Text(
                    stringResource(R.string.companion_mailbox),
                    modifier = Modifier.semantics { heading() },
                    style = MaterialTheme.typography.headlineLarge,
                )
                Text(syncTime(state.lastSyncAt), style = MaterialTheme.typography.bodyMedium)
                if (state.status == SyncStatus.OFFLINE && state.lastSyncAt != null) {
                    Text(
                        stringResource(R.string.companion_sync_cached),
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                state.message?.let { message ->
                    Text(
                        message,
                        modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite },
                        style = MaterialTheme.typography.bodyMedium,
                    )
                }
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(onClick = { onRoute(Routes.home()) }) {
                        Text(stringResource(R.string.companion_open_web))
                    }
                    OutlinedButton(onClick = onSync, enabled = !state.busy) {
                        Text(stringResource(R.string.companion_refresh))
                    }
                }
                if (showPermissionSetup) {
                    TextButton(onClick = onPermissionSetup) {
                        Text(stringResource(R.string.companion_permission_setup))
                    }
                }
            }
        }
        item("pending-header") {
            val title = if (data.pendingFetchedAt == null) {
                stringResource(R.string.companion_pending)
            } else {
                stringResource(R.string.companion_pending_count, data.pending.size)
            }
            DashboardSection(title)
        }
        if (data.pending.isEmpty() && data.pendingFetchedAt != null) {
            item("pending-empty") {
                Text(
                    stringResource(R.string.companion_pending_empty),
                    Modifier.padding(horizontal = PagePadding),
                    style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
        items(data.pending.take(PREVIEW_ROWS), key = { "decision:${it.id}" }) { item ->
            val label = stringResource(
                when {
                    item.check -> R.string.companion_check_label
                    item.options.isNotEmpty() -> R.string.companion_choice_label
                    else -> R.string.companion_decision_label
                },
            )
            DashboardRow(
                item.summary.ifBlank { label },
                listOf(label, item.task).filter(String::isNotBlank).joinToString(" · "),
                Routes.decision(item.id),
                onRoute,
            )
        }
        if (data.pending.size > PREVIEW_ROWS) {
            item("pending-more") {
                DashboardRow(
                    stringResource(R.string.companion_pending_more, data.pending.size - PREVIEW_ROWS),
                    "",
                    Routes.home(),
                    onRoute,
                )
            }
        }
        if (data.blocked.isNotEmpty()) {
            item("blocked-header") {
                DashboardSection(stringResource(R.string.companion_terminal_count, data.blocked.size))
            }
            items(data.blocked.take(PREVIEW_ROWS), key = { "pane:${it.id}" }) { item ->
                DashboardRow(
                    item.title.ifBlank { stringResource(R.string.companion_terminal) },
                    listOf(item.machineName, item.summary).filter(String::isNotBlank).joinToString(" · "),
                    Routes.paneDecision(item.id),
                    onRoute,
                )
            }
        }
        if (data.tasks.isNotEmpty()) {
            item("task-header") { DashboardSection(stringResource(R.string.companion_tasks)) }
            items(data.tasks.take(PREVIEW_ROWS), key = { "task:${it.path}" }) { item ->
                val deliveryRoute = item.delivery?.let { Routes.delivery(item.path) }
                Column {
                    DashboardRow(
                        item.title,
                        listOf(taskStatus(item.status), item.summary).filter(String::isNotBlank).joinToString(" · "),
                        item.decision.takeIf { id -> data.pending.any { it.id == id } }?.let(Routes::decision)
                            ?: Routes.task(item.path),
                        onRoute,
                    )
                    if (deliveryRoute != null) {
                        TextButton(
                            onClick = { onRoute(deliveryRoute) },
                            modifier = Modifier.align(Alignment.End).padding(end = PagePadding),
                        ) {
                            Text(stringResource(R.string.companion_delivery))
                        }
                    }
                }
            }
        }
        if (data.completed.isNotEmpty()) {
            item("completed-header") {
                DashboardSection(stringResource(R.string.companion_completed))
            }
            items(data.completed.take(PREVIEW_ROWS), key = { "completed:${it.path}" }) { item ->
                DashboardRow(item.title, "", Routes.task(item.path), onRoute)
            }
        }
        item("inbox") {
            val unread = data.inbox.count { it.unread > 0 && !it.muted }
            DashboardRow(
                stringResource(R.string.companion_inbox),
                if (data.inboxFetchedAt != null) stringResource(R.string.companion_inbox_count, unread) else "",
                Routes.inbox(),
                onRoute,
            )
        }
        item("nodes") {
            DashboardRow(
                stringResource(R.string.companion_nodes),
                if (data.stateFetchedAt != null) {
                    stringResource(R.string.companion_nodes_count, data.nodes.count { it.online }, data.nodes.size)
                } else {
                    ""
                },
                Routes.devices(),
                onRoute,
            )
        }
        item("timers") {
            DashboardRow(
                stringResource(R.string.companion_timers),
                if (data.timersFetchedAt != null) {
                    stringResource(R.string.companion_count, data.timers.count { it.enabled })
                } else {
                    ""
                },
                Routes.timers(),
                onRoute,
            )
        }
        item("bottom-space") { Box(Modifier.size(8.dp)) }
    }
}

@Composable
private fun taskStatus(status: String): String = stringResource(
    when (status) {
        "wait" -> R.string.companion_task_wait
        "work" -> R.string.companion_task_work
        "ship" -> R.string.companion_task_ship
        "review" -> R.string.companion_task_review
        "offline" -> R.string.companion_task_offline
        "stalled" -> R.string.companion_task_stalled
        else -> R.string.companion_task_idle
    },
)

@Composable
private fun DashboardSection(title: String) {
    Text(
        title,
        Modifier.padding(start = PagePadding, end = PagePadding, top = 10.dp).semantics { heading() },
        style = MaterialTheme.typography.titleMedium,
    )
}

@Composable
private fun DashboardRow(title: String, detail: String, route: String?, onRoute: (String) -> Unit) {
    val row = Modifier.fillMaxWidth().padding(horizontal = PagePadding)
    val colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerLow)
    val shape = RoundedCornerShape(16.dp)
    val content: @Composable () -> Unit = {
        Column(Modifier.padding(horizontal = 14.dp, vertical = 12.dp)) {
            Text(title, style = MaterialTheme.typography.titleSmall, maxLines = 2, overflow = TextOverflow.Ellipsis)
            if (detail.isNotBlank()) {
                Text(
                    detail,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
    if (route == null) {
        Card(row, shape = shape, colors = colors) { content() }
    } else {
        Card(onClick = { onRoute(route) }, modifier = row, shape = shape, colors = colors) { content() }
    }
}

@Composable
internal fun ConnectionBadge(status: SyncStatus) {
    val colors = MaterialTheme.colorScheme
    val background = when (status) {
        SyncStatus.SYNCED -> colors.tertiaryContainer
        SyncStatus.OFFLINE -> colors.errorContainer
        else -> colors.primaryContainer
    }
    val foreground = when (status) {
        SyncStatus.SYNCED -> colors.onTertiaryContainer
        SyncStatus.OFFLINE -> colors.onErrorContainer
        else -> colors.onPrimaryContainer
    }
    Surface(
        color = background,
        contentColor = foreground,
        shape = CircleShape,
        modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite },
    ) {
        Row(
            Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Surface(Modifier.size(6.dp), shape = CircleShape, color = foreground) {}
            Text(stringResource(status.label()), style = MaterialTheme.typography.labelMedium)
        }
    }
}

@Composable
internal fun syncTime(lastSync: Instant?): String {
    if (lastSync == null) return stringResource(R.string.companion_sync_none)
    val rendered = DateUtils.formatDateTime(
        LocalContext.current,
        lastSync.toEpochMilli(),
        DateUtils.FORMAT_SHOW_DATE or DateUtils.FORMAT_SHOW_TIME or DateUtils.FORMAT_ABBREV_MONTH,
    )
    return stringResource(R.string.companion_sync_time, rendered)
}
