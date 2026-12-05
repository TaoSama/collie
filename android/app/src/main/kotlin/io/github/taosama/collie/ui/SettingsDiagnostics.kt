package io.github.taosama.collie.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import io.github.taosama.collie.R
import io.github.taosama.collie.diagnostics.BackgroundExit
import io.github.taosama.collie.diagnostics.PhoneReadiness
import io.github.taosama.collie.diagnostics.PhoneRom
import io.github.taosama.collie.diagnostics.PhoneSettingsPage
import io.github.taosama.collie.diagnostics.phoneReadiness
import io.github.taosama.collie.notification.NotificationPermissionStatus

@Composable
internal fun rememberPhoneReadiness(permissions: NotificationPermissionStatus?): PhoneReadiness? {
    val context = LocalContext.current
    var revision by remember { mutableIntStateOf(0) }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { revision++ }
    val readiness by produceState<PhoneReadiness?>(null, context, permissions, revision) {
        value = permissions?.let { phoneReadiness(context, it) }
    }
    return readiness.takeIf { permissions != null }
}

@Composable
internal fun SettingsDiagnostics(
    report: PhoneReadiness?,
    remindersEnabled: Boolean,
    keepAliveEnabled: Boolean,
    initiallyExpanded: Boolean,
    open: (PhoneSettingsPage) -> Unit,
) {
    var expandedOverride by rememberSaveable(initiallyExpanded) { mutableStateOf<Boolean?>(null) }
    val hasIssues = report?.hasIssues(remindersEnabled, keepAliveEnabled) == true
    val expanded = expandedOverride ?: (hasIssues || initiallyExpanded)
    val status = when {
        report == null -> R.string.companion_diagnostics_checking
        hasIssues -> R.string.companion_diagnostics_attention
        else -> R.string.companion_diagnostics_normal
    }
    val expansion = stringResource(
        if (expanded) R.string.companion_diagnostics_expanded else R.string.companion_diagnostics_collapsed,
    )
    val rightToLeft = LocalLayoutDirection.current == LayoutDirection.Rtl
    CompanionCard {
        Column {
            val header = if (hasIssues) Modifier.background(collieColors.attnSoft) else Modifier
            Row(
                header.fillMaxWidth().heightIn(min = 48.dp)
                    .clickable(
                        role = Role.Button,
                        onClickLabel = stringResource(
                            if (expanded) R.string.companion_diagnostics_collapse
                            else R.string.companion_diagnostics_expand,
                        ),
                    ) { expandedOverride = !expanded }
                    .semantics { stateDescription = expansion }
                    .padding(horizontal = 14.dp, vertical = 6.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    stringResource(R.string.companion_diagnostics_heading, stringResource(status)),
                    Modifier.weight(1f),
                    style = MaterialTheme.typography.titleSmall,
                    color = if (hasIssues) collieColors.attn else collieColors.fg,
                )
                val rotation = if (expanded == rightToLeft) 90f else -90f
                Box(Modifier.rotate(rotation)) { DisclosureChevron() }
            }
            if (expanded && report != null) {
                PhoneDiagnosticRows(report, remindersEnabled, keepAliveEnabled, open)
            }
        }
    }
}

@Composable
private fun PhoneDiagnosticRows(
    report: PhoneReadiness,
    remindersEnabled: Boolean,
    keepAliveEnabled: Boolean,
    open: (PhoneSettingsPage) -> Unit,
) {
    val colors = collieColors
    CompanionDivider()
    NotificationDiagnosticRow(
        title = R.string.companion_notification_permission,
        enabled = report.notifications.notificationsEnabled,
    ) { open(PhoneSettingsPage.NOTIFICATIONS) }
    CompanionDivider()
    NotificationDiagnosticRow(
        title = R.string.companion_diagnostics_keepalive_channel,
        enabled = report.notifications.keepAliveChannelVisible,
        warnIfDisabled = keepAliveEnabled,
    ) { open(PhoneSettingsPage.KEEPALIVE_CHANNEL) }
    CompanionDivider()
    NotificationDiagnosticRow(
        title = R.string.companion_diagnostics_reminder_channel,
        enabled = report.notifications.reminderChannelVisible,
        warnIfDisabled = remindersEnabled,
    ) { open(PhoneSettingsPage.REMINDER_CHANNEL) }
    CompanionDivider()
    SettingsActionRow(
        title = stringResource(R.string.companion_diagnostics_battery),
        status = stringResource(
            if (report.batteryUnrestricted) R.string.companion_diagnostics_unrestricted
            else R.string.companion_diagnostics_battery_restricted,
        ),
        statusTone = if (report.batteryUnrestricted) colors.ok else colors.attn,
    ) { open(PhoneSettingsPage.BATTERY) }
    CompanionDivider()
    SettingsActionRow(
        title = stringResource(R.string.companion_diagnostics_background),
        status = stringResource(
            if (report.backgroundRestricted) R.string.companion_diagnostics_background_restricted
            else R.string.companion_diagnostics_unrestricted,
        ),
        statusTone = if (report.backgroundRestricted) colors.attn else colors.ok,
    ) { open(PhoneSettingsPage.APP_DETAILS) }
    CompanionDivider()
    SettingsActionRow(
        title = stringResource(R.string.companion_diagnostics_exit),
        detail = stringResource(report.previousExit.label()),
        status = if (report.previousExit.needsAttention) {
            stringResource(R.string.companion_diagnostics_attention)
        } else {
            null
        },
        statusTone = colors.attn,
    ) { open(PhoneSettingsPage.APP_DETAILS) }
    CompanionDivider()
    SettingsActionRow(
        title = stringResource(R.string.companion_diagnostics_autostart),
        detail = stringResource(R.string.companion_diagnostics_autostart_help, stringResource(report.rom.label())),
    ) { open(PhoneSettingsPage.AUTOSTART) }
}

@Composable
private fun NotificationDiagnosticRow(
    title: Int,
    enabled: Boolean,
    warnIfDisabled: Boolean = true,
    onClick: () -> Unit,
) {
    val colors = collieColors
    SettingsActionRow(
        title = stringResource(title),
        status = stringResource(if (enabled) R.string.companion_settings_on else R.string.companion_settings_off),
        statusTone = when {
            enabled -> colors.ok
            warnIfDisabled -> colors.attn
            else -> colors.fg3
        },
        onClick = onClick,
    )
}

private fun BackgroundExit.label(): Int = when (this) {
    BackgroundExit.NONE -> R.string.companion_diagnostics_exit_none
    BackgroundExit.LOW_MEMORY -> R.string.companion_diagnostics_exit_memory
    BackgroundExit.RESOURCE_LIMIT -> R.string.companion_diagnostics_exit_resource
    BackgroundExit.FROZEN -> R.string.companion_diagnostics_exit_frozen
    BackgroundExit.KILLED -> R.string.companion_diagnostics_exit_killed
    BackgroundExit.UNAVAILABLE -> R.string.companion_diagnostics_exit_unavailable
}

internal fun PhoneRom.label(): Int = when (this) {
    PhoneRom.HYPER_OS -> R.string.companion_diagnostics_rom_hyper
    PhoneRom.MIUI -> R.string.companion_diagnostics_rom_miui
    PhoneRom.COLOR_OS -> R.string.companion_diagnostics_rom_color
    PhoneRom.ORIGIN_OS -> R.string.companion_diagnostics_rom_origin
    PhoneRom.MAGIC_OS -> R.string.companion_diagnostics_rom_magic
    PhoneRom.ANDROID -> R.string.companion_diagnostics_rom_android
}
