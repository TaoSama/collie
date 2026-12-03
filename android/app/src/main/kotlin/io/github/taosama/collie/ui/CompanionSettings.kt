package io.github.taosama.collie.ui

import android.Manifest
import android.appwidget.AppWidgetManager
import android.content.ComponentName
import android.content.Intent
import android.net.Uri
import android.provider.Settings
import android.util.Log
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.github.taosama.collie.R
import io.github.taosama.collie.notification.NotificationPermissionStatus
import io.github.taosama.collie.sync.CompanionRuntime
import io.github.taosama.collie.sync.CompanionState
import io.github.taosama.collie.widget.MailboxWidgetReceiver
import io.github.taosama.collie.widget.WidgetConfigActivity
import io.github.taosama.collie.widget.WidgetConfig
import io.github.taosama.collie.widget.WidgetConfigStore
import io.github.taosama.collie.widget.WidgetSize
import java.io.IOException

@Composable
internal fun CompanionSettings(
    runtime: CompanionRuntime,
    state: CompanionState,
    permissions: NotificationPermissionStatus,
    openIntent: (Intent) -> Unit,
    showMessage: (Int) -> Unit,
    onPermissionChange: () -> Unit,
) {
    val context = LocalContext.current
    val notifications = runtime.notifications
    val notificationSettings by notifications.settings.collectAsStateWithLifecycle()
    val widgetManager = remember(context) { AppWidgetManager.getInstance(context) }
    val widgetConfigs = remember(context) { WidgetConfigStore(context) }
    val widgetComponent = remember(context) { ComponentName(context, MailboxWidgetReceiver::class.java) }
    var systemRevision by remember { mutableIntStateOf(0) }
    val permissionRequest = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        onPermissionChange()
        runtime.refreshSurfaces()
    }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) {
        systemRevision++
        runtime.refreshSurfaces()
    }
    val activeLongTasks = state.dashboard.tasks.filter { it.long && it.status == "work" }
    val widgetInstances = remember(widgetManager, widgetComponent, systemRevision) {
        widgetManager.getAppWidgetIds(widgetComponent).sorted().map { id ->
            id to WidgetSize.current(context, id).label
        }
    }

    var showUnpair by remember { mutableStateOf(false) }
    if (showUnpair) UnpairDialog(runtime::unpair) { showUnpair = false }

    LazyColumn(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        item("title") {
            Text(
                stringResource(R.string.companion_settings),
                Modifier.padding(PagePadding).semantics { heading() },
                style = MaterialTheme.typography.headlineMedium,
            )
        }
        item("connection") {
            SettingsSection(R.string.companion_settings_connection) {
                ConnectionBadge(state.status)
                Text(
                    state.origin.orEmpty(),
                    style = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace),
                )
                SettingsDetail(syncTime(state.lastSyncAt))
                OutlinedButton(onClick = { showUnpair = true }, enabled = !state.busy) {
                    Text(stringResource(R.string.companion_unpair), color = MaterialTheme.colorScheme.error)
                }
            }
        }
        item("system-notifications") {
            SettingsSection(R.string.companion_notifications) {
                Text(stringResource(R.string.companion_notification_permission), style = MaterialTheme.typography.titleSmall)
                SettingsDetail(
                    stringResource(
                        if (permissions.notificationsEnabled) R.string.companion_notification_granted
                        else R.string.companion_notification_denied,
                    ),
                )
                if (!permissions.notificationsEnabled) {
                    TextButton(onClick = { permissionRequest.launch(Manifest.permission.POST_NOTIFICATIONS) }) {
                        Text(stringResource(R.string.companion_allow_notification))
                    }
                }
                TextButton(onClick = { openIntent(notifications.appNotificationSettingsIntent()) }) {
                    Text(stringResource(R.string.companion_notification_settings))
                }
                SettingsDetail(
                    stringResource(
                        if (permissions.promotionAllowed) R.string.companion_promotion_allowed
                        else R.string.companion_promotion_disabled,
                    ),
                )
                TextButton(onClick = { openIntent(notifications.promotedSettingsIntent()) }) {
                    Text(stringResource(R.string.companion_promotion_settings))
                }
            }
        }
        item("notification-switches") {
            Column(
                Modifier.padding(horizontal = PagePadding),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                SettingsSwitch(
                    title = stringResource(R.string.companion_live_switch),
                    detail = stringResource(R.string.companion_live_summary),
                    checked = notificationSettings.liveEnabled,
                    onValue = notifications::setLiveEnabled,
                )
                if (!permissions.liveChannelVisible) {
                    SettingsDetail(stringResource(R.string.companion_live_channel_disabled))
                }
                SettingsSwitch(
                    title = stringResource(R.string.companion_reminders_switch),
                    detail = stringResource(R.string.companion_reminders_summary),
                    checked = notificationSettings.remindersEnabled,
                    onValue = notifications::setRemindersEnabled,
                )
                if (!permissions.ordinaryChannelVisible) {
                    SettingsDetail(stringResource(R.string.companion_reminder_channel_disabled))
                }
            }
        }
        item("followed-header") {
            SettingsSection(R.string.companion_followed) {
                SettingsDetail(stringResource(R.string.companion_followed_help))
                if (state.dashboard.leaders.isEmpty() && activeLongTasks.isEmpty()) {
                    SettingsDetail(stringResource(R.string.companion_followed_empty))
                }
            }
        }
        items(state.dashboard.leaders, key = { "leader:${it.id}" }) { leader ->
            SettingsSwitch(
                title = leader.title,
                detail = leader.machineName,
                checked = leader.id in notificationSettings.followedIds,
                onValue = {
                    notifications.setFollowed(leader.id, it)
                },
                modifier = Modifier.padding(horizontal = PagePadding),
            )
        }
        items(activeLongTasks, key = { "follow-task:${it.path}" }) { task ->
            SettingsSwitch(
                title = task.title,
                detail = stringResource(R.string.companion_long_task),
                checked = task.path in notificationSettings.followedIds,
                onValue = { notifications.setFollowed(task.path, it) },
                modifier = Modifier.padding(horizontal = PagePadding),
            )
        }
        item("widgets-header") {
            SettingsSection(R.string.companion_widgets) {
                if (widgetInstances.isEmpty()) SettingsDetail(stringResource(R.string.companion_widgets_empty))
                if (widgetManager.isRequestPinAppWidgetSupported) {
                    TextButton(onClick = {
                        try {
                            if (!widgetManager.requestPinAppWidget(widgetComponent, null, null)) {
                                showMessage(R.string.companion_widget_add_failed)
                            }
                        } catch (failure: IllegalStateException) {
                            Log.i("Collie", "Widget pin request unavailable", failure)
                            showMessage(R.string.companion_widget_add_failed)
                        }
                    }) {
                        Text(stringResource(R.string.companion_widget_add))
                    }
                }
            }
        }
        items(widgetInstances, key = { "widget:${it.first}" }) { (id, size) ->
            val configuration by produceState<WidgetConfig?>(null, id, systemRevision) {
                try {
                    value = widgetConfigs.read(id)
                } catch (failure: IOException) {
                    Log.w("Collie", "Could not read the widget configuration", failure)
                }
            }
            Row(
                Modifier.fillMaxWidth().padding(horizontal = PagePadding),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Column(Modifier.weight(1f)) {
                    Text(stringResource(R.string.companion_widget_instance, id))
                    val configurationText = configuration?.let { "${it.filter.type.label} · ${it.density.label}" }
                    SettingsDetail(listOfNotNull(size, configurationText).joinToString(" · "))
                }
                TextButton(onClick = { openIntent(WidgetConfigActivity.intent(context, id)) }) {
                    Text(stringResource(R.string.companion_widget_configure))
                }
            }
        }
        item("background") {
            SettingsSection(R.string.companion_background) {
                SettingsDetail(stringResource(R.string.companion_background_help))
                TextButton(onClick = {
                    openIntent(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", context.packageName, null)))
                }) {
                    Text(stringResource(R.string.companion_background_open))
                }
            }
        }
    }
}

@Composable
private fun SettingsSection(title: Int, content: @Composable () -> Unit) {
    Column(
        Modifier.fillMaxWidth().padding(horizontal = PagePadding).padding(bottom = 8.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
        Text(
            stringResource(title),
            Modifier.padding(top = 8.dp).semantics { heading() },
            style = MaterialTheme.typography.titleMedium,
        )
        content()
    }
}

@Composable
private fun SettingsSwitch(
    title: String,
    detail: String,
    checked: Boolean,
    onValue: (Boolean) -> Unit,
    modifier: Modifier = Modifier,
) {
    Row(
        modifier.fillMaxWidth().heightIn(min = 48.dp).toggleable(checked, role = Role.Switch, onValueChange = onValue),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f).padding(vertical = 6.dp)) {
            Text(title, style = MaterialTheme.typography.titleSmall)
            if (detail.isNotBlank()) SettingsDetail(detail)
        }
        Switch(checked = checked, onCheckedChange = null)
    }
}

@Composable
private fun SettingsDetail(text: String) {
    Text(text, color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodyMedium)
}
