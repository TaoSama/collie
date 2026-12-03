package io.github.taosama.collie.widget

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.colorResource
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.taosama.collie.R
import io.github.taosama.collie.data.Dashboard

@Composable
internal fun WidgetSettings(
    initial: WidgetConfig,
    dashboard: Dashboard,
    scope: String?,
    currentSize: WidgetSize,
    onClose: () -> Unit,
    onSave: (WidgetConfig, (String) -> Unit) -> Unit,
) {
    var config by rememberSaveable(stateSaver = widgetConfigSaver) { mutableStateOf(initial) }
    var preview by rememberSaveable { mutableStateOf(currentSize) }
    var error by rememberSaveable { mutableStateOf<String?>(null) }
    var submitting by remember { mutableStateOf(false) }
    val bound = config.filter.type == WidgetFilterType.TASK || config.filter.type == WidgetFilterType.MACHINE
    val canSave = config.modules.isNotEmpty() && (!bound || config.filter.value.isNotEmpty())

    PaperTheme {
        Scaffold(
            bottomBar = {
                Surface(color = colorResource(R.color.mailbox_paper_highlight)) {
                    Row(
                        modifier = Modifier.fillMaxWidth().navigationBarsPadding()
                            .padding(horizontal = 20.dp, vertical = 8.dp),
                        horizontalArrangement = Arrangement.End,
                    ) {
                        TextButton(onClick = onClose, enabled = !submitting) { Text("取消") }
                        Button(
                            enabled = canSave && !submitting,
                            onClick = {
                                submitting = true
                                error = null
                                onSave(config) {
                                    error = it
                                    submitting = false
                                }
                            },
                        ) { Text("保存") }
                    }
                }
            },
        ) { padding ->
            Column(
                Modifier.fillMaxSize().padding(padding).verticalScroll(rememberScrollState())
                    .padding(horizontal = 20.dp, vertical = 16.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text("待答信箱设置", style = MaterialTheme.typography.headlineSmall, fontFamily = FontFamily.Serif)
                Text("桌面档位 ${currentSize.label} · 长按 Widget 调整大小", style = MaterialTheme.typography.bodyMedium)
                SectionLabel("尺寸预览")
                WidgetSize.entries.chunked(3).forEach { group ->
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        group.forEach { size ->
                            FilterChip(selected = preview == size, onClick = { preview = size }, label = { Text(size.label) })
                        }
                    }
                }
                SettingsPreview(preview, config, dashboard, scope)

                SectionLabel("显示模块")
                WidgetModule.entries.forEach { module ->
                    val selected = module in config.modules
                    val enabled = !selected || (
                        config.modules.size > 1 &&
                            (config.filter.type != WidgetFilterType.PENDING || module != WidgetModule.PENDING)
                        )
                    SettingSwitch(module.label, module.description, selected, enabled) { checked ->
                        config = config.copy(
                            modules = if (checked) config.modules + module else config.modules - module,
                        )
                    }
                }

                SectionLabel("筛选")
                WidgetFilterType.entries.chunked(2).forEach { group ->
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        group.forEach { type ->
                            FilterChip(
                                selected = config.filter.type == type,
                                onClick = {
                                    if (config.filter.type != type) {
                                        val modules = if (type == WidgetFilterType.PENDING) {
                                            config.modules + WidgetModule.PENDING
                                        } else config.modules
                                        config = config.copy(filter = WidgetFilter(type), modules = modules)
                                    }
                                },
                                label = { Text(type.label) },
                            )
                        }
                    }
                }
                if (bound) {
                    FilterTargets(config.filter, dashboard, scope) { config = config.copy(filter = it) }
                }

                SectionLabel("密度")
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    WidgetDensity.entries.forEach { density ->
                        FilterChip(
                            selected = config.density == density,
                            onClick = { config = config.copy(density = density) },
                            label = { Text(density.label) },
                        )
                    }
                }
                SettingSwitch("桌面快捷确认", "在宽度足够的已看确认行显示「✓ 已看」", config.quickAcknowledge) {
                    config = config.copy(quickAcknowledge = it)
                }
                error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
            }
        }
    }
}

@Composable
private fun SettingsPreview(size: WidgetSize, config: WidgetConfig, dashboard: Dashboard, scope: String?) {
    val rows = dashboard.mailboxRows(config, size, LocalDensity.current.fontScale, scope)
    Surface(
        modifier = Modifier.widthIn(max = size.size.width).fillMaxWidth(),
        shape = RoundedCornerShape(20.dp),
        border = BorderStroke(1.dp, colorResource(R.color.mailbox_rule)),
        color = colorResource(R.color.mailbox_paper_highlight),
    ) {
        Column(Modifier.padding(10.dp), verticalArrangement = Arrangement.spacedBy(5.dp)) {
            Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                if (size != WidgetSize.STRIP) {
                    Image(painterResource(R.drawable.mailbox_envelope), contentDescription = null, Modifier.size(16.dp))
                }
                Text("待答信箱", fontFamily = FontFamily.Serif, fontWeight = FontWeight.SemiBold)
            }
            Text(
                "${rows.pendingCount} 待答",
                color = MaterialTheme.colorScheme.primary,
                fontFamily = FontFamily.Monospace,
                style = MaterialTheme.typography.labelMedium,
            )
            if (size.showCategories) {
                Text(
                    config.categories.joinToString(" · ") { if (size.isWide) it.label else it.shortLabel },
                    style = MaterialTheme.typography.labelSmall,
                    maxLines = 1, overflow = TextOverflow.Ellipsis,
                )
            }
            if (rows.selected.isEmpty()) {
                RulePreview()
                Text(
                    if (scope == null) "待配对" else "暂无内容",
                    style = MaterialTheme.typography.bodySmall,
                )
            }
            rows.selected.forEach { row ->
                RulePreview()
                Text(row.title, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (size.isWide && size != WidgetSize.WIDE_SHORT && row.summary.isNotBlank()) {
                    Text(
                        row.summary, style = MaterialTheme.typography.labelSmall,
                        color = colorResource(R.color.mailbox_meta),
                        maxLines = 1, overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
}

@Composable
private fun FilterTargets(filter: WidgetFilter, dashboard: Dashboard, scope: String?, select: (WidgetFilter) -> Unit) {
    var expanded by rememberSaveable { mutableStateOf(false) }
    val candidates = if (filter.type == WidgetFilterType.TASK) {
        dashboard.tasks.map { it.path to it.title.ifBlank { it.path.substringAfterLast('/') } }
    } else {
        dashboard.nodes.map { it.id to it.name }
    }
    val choices = scope?.let { pairing ->
        candidates.map { (target, name) -> WidgetFilter.bound(filter.type, pairing, target) to name }
    }.orEmpty()
    val selected = choices.firstOrNull { it.first == filter }?.second ?: when {
        filter.value.isNotEmpty() -> "已无匹配"
        scope == null -> "配对后可选择"
        choices.isEmpty() -> "暂无可选对象"
        filter.type == WidgetFilterType.TASK -> "选择任务"
        else -> "选择电脑"
    }
    Column {
        OutlinedButton(onClick = { expanded = true }, enabled = choices.isNotEmpty()) {
            Text(selected, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        DropdownMenu(expanded = expanded && choices.isNotEmpty(), onDismissRequest = { expanded = false }) {
            choices.forEach { (option, label) ->
                DropdownMenuItem(
                    text = { Text(label, maxLines = 2, overflow = TextOverflow.Ellipsis) },
                    onClick = {
                        select(option)
                        expanded = false
                    },
                )
            }
        }
    }
}

@Composable
private fun SettingSwitch(
    label: String,
    description: String,
    selected: Boolean,
    enabled: Boolean = true,
    change: (Boolean) -> Unit,
) {
    RulePreview()
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp)
            .toggleable(value = selected, enabled = enabled, role = Role.Switch, onValueChange = change),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Column(Modifier.weight(1f)) {
            Text(label, style = MaterialTheme.typography.bodyLarge)
            Text(description, style = MaterialTheme.typography.bodySmall, color = colorResource(R.color.mailbox_meta))
        }
        Switch(selected, onCheckedChange = null, enabled = enabled)
    }
}

@Composable
private fun SectionLabel(title: String) {
    Text(
        title, modifier = Modifier.padding(top = 12.dp),
        color = MaterialTheme.colorScheme.primary,
        style = MaterialTheme.typography.titleMedium,
        fontWeight = FontWeight.SemiBold,
    )
}

@Composable
private fun RulePreview() {
    HorizontalDivider(color = colorResource(R.color.mailbox_rule))
}

@Composable
private fun PaperTheme(content: @Composable () -> Unit) {
    val palette = if (isSystemInDarkTheme()) darkColorScheme() else lightColorScheme()
    MaterialTheme(
        colorScheme = palette.copy(
            background = colorResource(R.color.mailbox_paper),
            onBackground = colorResource(R.color.mailbox_ink),
            surface = colorResource(R.color.mailbox_paper),
            onSurface = colorResource(R.color.mailbox_ink),
            surfaceContainer = colorResource(R.color.mailbox_paper_highlight),
            onSurfaceVariant = colorResource(R.color.mailbox_meta),
            outline = colorResource(R.color.mailbox_rule),
            primary = colorResource(R.color.mailbox_stamp),
            onPrimary = colorResource(R.color.mailbox_on_stamp),
            secondaryContainer = colorResource(R.color.mailbox_stamp),
            onSecondaryContainer = colorResource(R.color.mailbox_on_stamp),
        ),
        content = content,
    )
}

@Composable
internal fun WidgetSettingsError(onClose: () -> Unit) {
    PaperTheme {
        Column(
            Modifier.fillMaxSize().background(colorResource(R.color.mailbox_paper)).padding(20.dp),
            verticalArrangement = Arrangement.Center,
        ) {
            Text("无法读取信箱设置", style = MaterialTheme.typography.titleMedium)
            Spacer(Modifier.size(8.dp))
            Button(onClick = onClose) { Text("关闭") }
        }
    }
}

private val widgetConfigSaver = listSaver<WidgetConfig, String>(
    save = { config ->
        listOf(
            config.modules.joinToString(",") { it.name }, config.filter.type.name, config.filter.value,
            config.density.name, config.quickAcknowledge.toString(), config.categoryName,
        )
    },
    restore = { values ->
        WidgetConfig(
            values[0].split(",").mapTo(mutableSetOf(), WidgetModule::valueOf),
            WidgetFilter(WidgetFilterType.valueOf(values[1]), values[2]),
            WidgetDensity.valueOf(values[3]), values[4].toBoolean(), values[5],
        )
    },
)
