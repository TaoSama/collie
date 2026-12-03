package io.github.taosama.collie.ui

import android.text.format.DateUtils
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.taosama.collie.R
import io.github.taosama.collie.sync.CompanionState
import io.github.taosama.collie.sync.SyncStatus
import java.time.Instant

private const val PREVIEW_ROWS = 5

@Composable
internal fun DashboardScreen(
    state: CompanionState,
    onSync: () -> Unit,
    onRoute: (String) -> Unit,
    showPermissionSetup: Boolean,
    onPermissionSetup: () -> Unit,
) {
    val data = state.dashboard
    LazyColumn(
        Modifier.fillMaxWidth(),
        contentPadding = PaddingValues(start = PagePadding, end = PagePadding, top = 20.dp, bottom = 24.dp),
        verticalArrangement = Arrangement.spacedBy(20.dp),
    ) {
        item("status") {
            DashboardHeader(state, onSync, { onRoute(Routes.home()) }, showPermissionSetup, onPermissionSetup)
        }
        item("pending") {
            val title = if (data.pendingFetchedAt == null) {
                stringResource(R.string.companion_pending)
            } else {
                stringResource(R.string.companion_pending_count, data.pending.size)
            }
            val titleColor = if (data.pending.isNotEmpty()) companionAttentionColor()
                else MaterialTheme.colorScheme.onSurface
            DashboardSection(title, titleColor) {
                if (data.pending.isNotEmpty() || data.pendingFetchedAt != null) {
                    CompanionCard {
                        Column {
                            if (data.pending.isEmpty()) {
                                Text(
                                    stringResource(R.string.companion_pending_empty),
                                    Modifier.padding(horizontal = 14.dp, vertical = 12.dp),
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                            data.pending.take(PREVIEW_ROWS).forEachIndexed { index, item ->
                                key(item.id) {
                                    if (index > 0) CompanionDivider()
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
                            }
                            if (data.pending.size > PREVIEW_ROWS) {
                                CompanionDivider()
                                DashboardRow(
                                    stringResource(R.string.companion_pending_more, data.pending.size - PREVIEW_ROWS),
                                    "",
                                    Routes.home(),
                                    onRoute,
                                )
                            }
                        }
                    }
                }
            }
        }
        if (data.blocked.isNotEmpty()) {
            item("blocked") {
                DashboardSection(
                    stringResource(R.string.companion_terminal_count, data.blocked.size),
                    titleColor = companionAttentionColor(),
                ) {
                    CompanionCard {
                        Column {
                            data.blocked.take(PREVIEW_ROWS).forEachIndexed { index, item ->
                                key(item.id) {
                                    if (index > 0) CompanionDivider()
                                    DashboardRow(
                                        item.title.ifBlank { stringResource(R.string.companion_terminal) },
                                        listOf(item.machineName, item.summary).filter(String::isNotBlank).joinToString(" · "),
                                        Routes.paneDecision(item.id),
                                        onRoute,
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }
        if (data.tasks.isNotEmpty()) {
            item("tasks") {
                DashboardSection(stringResource(R.string.companion_tasks)) {
                    CompanionCard {
                        Column {
                            data.tasks.take(PREVIEW_ROWS).forEachIndexed { index, item ->
                                key(item.path) {
                                    if (index > 0) CompanionDivider()
                                    val decision = item.decision.takeIf { id -> data.pending.any { it.id == id } }
                                    DashboardRow(
                                        item.title,
                                        listOf(taskStatus(item.status), item.summary)
                                            .filter(String::isNotBlank).joinToString(" · "),
                                        decision?.let(Routes::decision) ?: Routes.task(item.path),
                                        onRoute,
                                    )
                                    Routes.deliveryFor(item)?.let { deliveryRoute ->
                                        TextButton(
                                            onClick = { onRoute(deliveryRoute) },
                                            modifier = Modifier.align(Alignment.End).padding(end = 8.dp),
                                            colors = linkButtonColors(),
                                        ) {
                                            Text(stringResource(R.string.companion_delivery))
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
        if (data.completed.isNotEmpty()) {
            item("completed") {
                DashboardSection(stringResource(R.string.companion_completed)) {
                    CompanionCard {
                        Column {
                            data.completed.take(PREVIEW_ROWS).forEachIndexed { index, item ->
                                key(item.path) {
                                    if (index > 0) CompanionDivider()
                                    DashboardRow(item.title, "", Routes.task(item.path), onRoute)
                                }
                            }
                        }
                    }
                }
            }
        }
        item("activity") {
            CompanionCard {
                Column {
                    val unread = data.inbox.count { it.unread > 0 && !it.muted }
                    DashboardRow(
                        stringResource(R.string.companion_inbox),
                        if (data.inboxFetchedAt != null) stringResource(R.string.companion_inbox_count, unread) else "",
                        Routes.inbox(),
                        onRoute,
                    )
                    CompanionDivider()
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
                    CompanionDivider()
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
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun DashboardHeader(
    state: CompanionState,
    onSync: () -> Unit,
    onOpenWeb: () -> Unit,
    showPermissionSetup: Boolean,
    onPermissionSetup: () -> Unit,
) {
    val colors = MaterialTheme.colorScheme
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(
            stringResource(R.string.companion_mailbox),
            modifier = Modifier.semantics { heading() },
            style = MaterialTheme.typography.headlineMedium,
        )
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp, Alignment.CenterVertically),
        ) {
            ConnectionBadge(state.status)
            Text(
                syncTime(state.lastSyncAt),
                modifier = Modifier.align(Alignment.CenterVertically),
                style = MaterialTheme.typography.bodySmall,
                color = colors.onSurfaceVariant,
            )
        }
        if (state.status == SyncStatus.OFFLINE && state.lastSyncAt != null) {
            Text(
                stringResource(R.string.companion_sync_cached),
                style = MaterialTheme.typography.bodyMedium,
                color = colors.onSurfaceVariant,
            )
        }
        state.message?.let { message ->
            Text(
                message,
                modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite },
                style = MaterialTheme.typography.bodyMedium,
            )
        }
        FlowRow(
            modifier = Modifier.padding(top = 4.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            OutlinedButton(
                onClick = onOpenWeb,
                shape = CompanionControlShape,
                border = BorderStroke(1.dp, colors.outlineVariant),
            ) {
                Text(stringResource(R.string.companion_open_web), color = colors.secondary)
            }
            TextButton(onClick = onSync, enabled = !state.busy) {
                Text(stringResource(R.string.companion_refresh))
            }
            if (showPermissionSetup) {
                TextButton(onClick = onPermissionSetup, colors = linkButtonColors()) {
                    Text(stringResource(R.string.companion_permission_setup))
                }
            }
        }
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
private fun DashboardSection(
    title: String,
    titleColor: Color = MaterialTheme.colorScheme.onSurface,
    content: @Composable () -> Unit,
) {
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(title, Modifier.semantics { heading() }, color = titleColor, style = MaterialTheme.typography.titleMedium)
        content()
    }
}

@Composable
private fun DashboardRow(title: String, detail: String, route: String?, onRoute: (String) -> Unit) {
    val navigation = if (route == null) Modifier else Modifier.clickable(role = Role.Button) { onRoute(route) }
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).then(navigation).padding(horizontal = 14.dp, vertical = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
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
        if (route != null) DisclosureChevron()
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
            Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
            horizontalArrangement = Arrangement.spacedBy(5.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Surface(Modifier.size(5.dp), shape = CircleShape, color = foreground) {}
            Text(stringResource(status.label()), style = MaterialTheme.typography.labelMedium)
        }
    }
}

@Composable
private fun linkButtonColors() = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.secondary)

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
