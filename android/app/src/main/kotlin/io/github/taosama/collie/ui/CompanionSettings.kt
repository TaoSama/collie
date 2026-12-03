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
import androidx.annotation.StringRes
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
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
import androidx.compose.ui.graphics.Color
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
import io.github.taosama.collie.widget.WidgetConfig
import io.github.taosama.collie.widget.WidgetConfigActivity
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

    val colors = MaterialTheme.colorScheme
    LazyColumn(
        Modifier.fillMaxWidth(),
        contentPadding = PaddingValues(start = PagePadding, end = PagePadding, top = 20.dp, bottom = 24.dp),
        verticalArrangement = Arrangement.spacedBy(18.dp),
    ) {
        item("title") {
            Text(
                stringResource(R.string.companion_settings),
                Modifier.semantics { heading() },
                style = MaterialTheme.typography.headlineMedium,
            )
        }
        item("connection") {
            SettingsSection(R.string.companion_settings_connection) {
                Column(
                    Modifier.padding(horizontal = 14.dp).padding(top = 12.dp, bottom = 4.dp),
                    verticalArrangement = Arrangement.spacedBy(5.dp),
                ) {
                    ConnectionBadge(state.status)
                    Text(
                        state.origin.orEmpty(),
                        style = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace),
                    )
                    Row(
                        Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        SettingsDetail(syncTime(state.lastSyncAt), modifier = Modifier.weight(1f))
                        OutlinedButton(
                            onClick = { showUnpair = true },
                            enabled = !state.busy,
                            shape = CompanionControlShape,
                            border = BorderStroke(
                                1.dp,
                                if (state.busy) colors.outlineVariant else colors.error.copy(alpha = 0.4f),
                            ),
                            colors = ButtonDefaults.outlinedButtonColors(contentColor = colors.error),
                        ) {
                            Text(stringResource(R.string.companion_unpair))
                        }
                    }
                }
            }
        }
        item("notifications") {
            SettingsSection(R.string.companion_notifications) {
                SettingsText(
                    stringResource(R.string.companion_notification_permission),
                    stringResource(
                        if (permissions.notificationsEnabled) R.string.companion_notification_granted
                        else R.string.companion_notification_denied,
                    ),
                    Modifier.padding(horizontal = 14.dp).padding(top = 12.dp, bottom = 4.dp),
                )
                if (!permissions.notificationsEnabled) {
                    SettingsAction(R.string.companion_allow_notification) {
                        permissionRequest.launch(Manifest.permission.POST_NOTIFICATIONS)
                    }
                }
                SettingsAction(R.string.companion_notification_settings) {
                    openIntent(notifications.appNotificationSettingsIntent())
                }
                CompanionDivider()
                SettingsAction(
                    R.string.companion_promotion_settings,
                    detail = stringResource(
                        if (permissions.promotionAllowed) R.string.companion_promotion_allowed
                        else R.string.companion_promotion_disabled,
                    ),
                ) {
                    openIntent(notifications.promotedSettingsIntent())
                }
                CompanionDivider()
                SettingsSwitch(
                    title = stringResource(R.string.companion_live_switch),
                    detail = stringResource(R.string.companion_live_summary),
                    checked = notificationSettings.liveEnabled,
                    onValue = notifications::setLiveEnabled,
                    notice = if (!permissions.liveChannelVisible) {
                        stringResource(R.string.companion_live_channel_disabled)
                    } else null,
                )
                CompanionDivider()
                SettingsSwitch(
                    title = stringResource(R.string.companion_reminders_switch),
                    detail = stringResource(R.string.companion_reminders_summary),
                    checked = notificationSettings.remindersEnabled,
                    onValue = notifications::setRemindersEnabled,
                    notice = if (!permissions.ordinaryChannelVisible) {
                        stringResource(R.string.companion_reminder_channel_disabled)
                    } else null,
                )
            }
        }
        item("followed-header") {
            SettingsSection(R.string.companion_followed) {
                Column(
                    Modifier.padding(horizontal = 14.dp, vertical = 12.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    SettingsDetail(stringResource(R.string.companion_followed_help))
                    if (state.dashboard.leaders.isEmpty() && activeLongTasks.isEmpty()) {
                        SettingsDetail(stringResource(R.string.companion_followed_empty))
                    }
                }
            }
        }
        items(state.dashboard.leaders, key = { "leader:${it.id}" }) { leader ->
            CompanionCard {
                SettingsSwitch(
                    title = leader.title,
                    detail = leader.machineName,
                    checked = leader.id in notificationSettings.followedIds,
                    onValue = { notifications.setFollowed(leader.id, it) },
                )
            }
        }
        items(activeLongTasks, key = { "follow-task:${it.path}" }) { task ->
            CompanionCard {
                SettingsSwitch(
                    title = task.title,
                    detail = stringResource(R.string.companion_long_task),
                    checked = task.path in notificationSettings.followedIds,
                    onValue = { notifications.setFollowed(task.path, it) },
                )
            }
        }
        item("widgets-header") {
            SettingsSection(R.string.companion_widgets) {
                if (widgetInstances.isEmpty()) {
                    SettingsDetail(
                        stringResource(R.string.companion_widgets_empty),
                        Modifier.padding(horizontal = 14.dp, vertical = 12.dp),
                    )
                }
                if (widgetManager.isRequestPinAppWidgetSupported) {
                    SettingsAction(R.string.companion_widget_add) {
                        try {
                            if (!widgetManager.requestPinAppWidget(widgetComponent, null, null)) {
                                showMessage(R.string.companion_widget_add_failed)
                            }
                        } catch (failure: IllegalStateException) {
                            Log.i("Collie", "Widget pin request unavailable", failure)
                            showMessage(R.string.companion_widget_add_failed)
                        }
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
            CompanionCard {
                Row(
                    Modifier.fillMaxWidth().padding(start = 14.dp, end = 6.dp),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    val configurationText = configuration?.let { "${it.filter.type.label} · ${it.density.label}" }
                    SettingsText(
                        stringResource(R.string.companion_widget_instance, id),
                        listOfNotNull(size, configurationText).joinToString(" · "),
                        Modifier.weight(1f).padding(vertical = 12.dp),
                    )
                    TextButton(
                        onClick = { openIntent(WidgetConfigActivity.intent(context, id)) },
                        colors = ButtonDefaults.textButtonColors(contentColor = colors.secondary),
                    ) {
                        Text(stringResource(R.string.companion_widget_configure))
                    }
                }
            }
        }
        item("background") {
            SettingsSection(R.string.companion_background) {
                SettingsAction(
                    R.string.companion_background_open,
                    detail = stringResource(R.string.companion_background_help),
                ) {
                    openIntent(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", context.packageName, null)))
                }
            }
        }
    }
}

@Composable
private fun SettingsSection(@StringRes title: Int, content: @Composable () -> Unit) {
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(
            stringResource(title),
            Modifier.semantics { heading() },
            style = MaterialTheme.typography.titleMedium,
        )
        CompanionCard { Column { content() } }
    }
}

@Composable
private fun SettingsAction(
    @StringRes title: Int,
    detail: String = "",
    onClick: () -> Unit,
) {
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).clickable(role = Role.Button, onClick = onClick)
            .padding(horizontal = 14.dp, vertical = 8.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        SettingsText(
            stringResource(title),
            detail,
            modifier = Modifier.weight(1f),
            titleColor = MaterialTheme.colorScheme.secondary,
        )
        DisclosureChevron()
    }
}

@Composable
private fun SettingsSwitch(
    title: String,
    detail: String,
    checked: Boolean,
    onValue: (Boolean) -> Unit,
    notice: String? = null,
) {
    val colors = MaterialTheme.colorScheme
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).toggleable(checked, role = Role.Switch, onValueChange = onValue)
            .padding(horizontal = 14.dp, vertical = 10.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            SettingsText(title, detail)
            notice?.let {
                Text(it, style = MaterialTheme.typography.bodySmall, color = companionAttentionColor())
            }
        }
        val trackColor = if (checked) colors.primary else colors.surfaceContainerHighest
        val strokeColor = if (checked) colors.primary else colors.outline
        Box(
            Modifier.size(width = 34.dp, height = 20.dp).background(trackColor, CircleShape)
                .border(1.dp, strokeColor, CircleShape).padding(3.dp),
            contentAlignment = if (checked) Alignment.CenterEnd else Alignment.CenterStart,
        ) {
            Box(Modifier.size(14.dp).background(if (checked) colors.onPrimary else colors.outline, CircleShape))
        }
    }
}

@Composable
private fun SettingsText(
    title: String,
    detail: String,
    modifier: Modifier = Modifier,
    titleColor: Color = MaterialTheme.colorScheme.onSurface,
) {
    Column(modifier, verticalArrangement = Arrangement.spacedBy(3.dp)) {
        Text(title, style = MaterialTheme.typography.titleSmall, color = titleColor)
        if (detail.isNotBlank()) SettingsDetail(detail)
    }
}

@Composable
private fun SettingsDetail(text: String, modifier: Modifier = Modifier) {
    Text(text, modifier, color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
}
