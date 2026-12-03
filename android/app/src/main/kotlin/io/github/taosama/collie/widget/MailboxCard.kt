package io.github.taosama.collie.widget

import android.content.Context
import android.content.Intent
import android.content.res.Configuration
import androidx.annotation.ColorRes
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.remember
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.glance.GlanceModifier
import androidx.glance.Image
import androidx.glance.ImageProvider
import androidx.glance.LocalContext
import androidx.glance.action.Action
import androidx.glance.action.actionParametersOf
import androidx.glance.action.clickable
import androidx.glance.appwidget.action.actionRunCallback
import androidx.glance.appwidget.action.actionSendBroadcast
import androidx.glance.appwidget.action.actionStartActivity
import androidx.glance.appwidget.appWidgetBackground
import androidx.glance.background
import androidx.glance.color.ColorProvider
import androidx.glance.layout.Alignment
import androidx.glance.layout.Box
import androidx.glance.layout.Column
import androidx.glance.layout.Row
import androidx.glance.layout.Spacer
import androidx.glance.layout.fillMaxHeight
import androidx.glance.layout.fillMaxSize
import androidx.glance.layout.fillMaxWidth
import androidx.glance.layout.height
import androidx.glance.layout.padding
import androidx.glance.layout.size
import androidx.glance.layout.width
import androidx.glance.semantics.contentDescription
import androidx.glance.semantics.semantics
import androidx.glance.text.FontFamily
import androidx.glance.text.FontWeight
import androidx.glance.text.Text
import androidx.glance.text.TextStyle
import androidx.glance.unit.ColorProvider
import io.github.taosama.collie.R
import io.github.taosama.collie.sync.CompanionState
import io.github.taosama.collie.sync.SyncStatus
import io.github.taosama.collie.ui.MainActivity
import io.github.taosama.collie.ui.Routes

private val LocalTextPalette = staticCompositionLocalOf<Map<Int, ColorProvider>> {
    error("Mailbox text palette unavailable")
}

@Composable
internal fun MailboxCard(
    appWidgetId: Int,
    state: CompanionState,
    config: WidgetConfig,
    size: WidgetSize,
) {
    val context = LocalContext.current
    val fontScale = context.resources.configuration.fontScale
    val rows = state.dashboard.mailboxRows(config, size, fontScale, state.scopeKey)
    val open = actionStartActivity(
        if (state.scopeKey != null) Routes.intent(context, Routes.home(), state.scopeKey)
        else Intent(context, MainActivity::class.java),
    )
    val inset = when (size) {
        WidgetSize.STRIP -> 6.dp
        WidgetSize.WIDE_SHORT -> 8.dp
        else -> if (config.density == WidgetDensity.COMFORTABLE) 12.dp else 9.dp
    }
    val textPalette = remember(context) { mailboxTextPalette(context) }
    CompositionLocalProvider(LocalTextPalette provides textPalette) {
        Column(
            modifier = GlanceModifier
                .fillMaxSize()
                .appWidgetBackground()
                .background(ImageProvider(R.drawable.mailbox_paper))
                .padding(
                    start = inset, end = inset,
                    top = if (size == WidgetSize.WIDE_SHORT) 4.dp else 7.dp,
                    bottom = 4.dp,
                ),
        ) {
            MailboxHeader(rows.pendingCount, size, open)
            if (size.showCategories && config.categories.size > 1 && state.scopeKey != null) {
                CategoryTabs(config, narrow = !size.isWide, fontScale = fontScale)
            }
            Column(GlanceModifier.fillMaxWidth().defaultWeight()) {
                if (state.scopeKey == null || rows.selected.isEmpty()) {
                    val status = when {
                        state.scopeKey == null -> state.message ?: "打开 Collie 配对"
                        state.status == SyncStatus.CONNECTING && state.lastSyncAt == null -> "正在同步"
                        state.status == SyncStatus.OFFLINE && state.lastSyncAt == null -> "暂时无法连接"
                        config.filter.type in setOf(WidgetFilterType.TASK, WidgetFilterType.MACHINE) -> "已无匹配"
                        else -> "这组暂无待办"
                    }
                    Rule()
                    Box(
                        modifier = GlanceModifier.fillMaxSize().clickable(open),
                        contentAlignment = Alignment.CenterStart,
                    ) {
                        MailText(status, color = R.color.mailbox_meta, lines = 2)
                    }
                } else {
                    rows.selected.forEach { row ->
                        Rule()
                        val action = actionStartActivity(Routes.intent(context, row.route, state.scopeKey))
                        val quickAction = row.checkId
                            ?.takeIf { config.quickAcknowledge && size.canAcknowledge && (size.isWide || fontScale < 1.3f) }
                            ?.let { decision ->
                                actionSendBroadcast(MailboxWidgetReceiver.acknowledgeIntent(
                                    context, appWidgetId, state.scopeKey, decision,
                                ))
                            }
                        MailboxItem(GlanceModifier.fillMaxWidth().defaultWeight(), row, size, fontScale, action, quickAction)
                    }
                }
            }
            MailboxFooter(context, state, appWidgetId, size)
        }
    }
}

@Composable
private fun MailboxHeader(count: Int, size: WidgetSize, open: Action) {
    if (size == WidgetSize.STRIP) {
        Column(
            modifier = GlanceModifier.fillMaxWidth().clickable(open).padding(bottom = 4.dp),
        ) {
            MailText("待答信箱", size = 12, bold = true, family = FontFamily.Serif)
            Postmark(count, short = true)
        }
    } else {
        Row(
            modifier = GlanceModifier.fillMaxWidth().clickable(open).padding(bottom = 3.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            MailText(
                "待答信箱", modifier = GlanceModifier.defaultWeight(),
                size = if (size == WidgetSize.WIDE_SHORT || !size.isWide) 13 else 15,
                bold = true, family = FontFamily.Serif,
            )
            Postmark(count, short = !size.isWide)
        }
    }
}

@Composable
private fun Postmark(count: Int, short: Boolean) {
    val number = if (count > 99) "99+" else count.toString()
    MailText(
        "$number ${if (short) "待答" else "待确认"}",
        modifier = GlanceModifier.background(ImageProvider(R.drawable.mailbox_postmark))
            .padding(horizontal = 3.dp, vertical = 1.dp),
        size = 9, bold = true, color = R.color.mailbox_stamp, family = FontFamily.Monospace,
    )
}

@Composable
private fun CategoryTabs(config: WidgetConfig, narrow: Boolean, fontScale: Float) {
    Row(GlanceModifier.fillMaxWidth().padding(bottom = 3.dp), verticalAlignment = Alignment.CenterVertically) {
        config.categories.forEachIndexed { index, category ->
            if (index > 0) Spacer(GlanceModifier.width(if (narrow) 4.dp else 9.dp))
            val active = config.category == category
            val action = actionRunCallback<SelectMailboxCategory>(actionParametersOf(CategoryParameter to category.name))
            val underline = if (active) {
                GlanceModifier.background(ImageProvider(R.drawable.mailbox_tab_underline))
            } else {
                GlanceModifier
            }
            val label = if (narrow && fontScale >= 1.3f) category.shortLabel else category.label
            MailText(
                label,
                modifier = underline.clickable(action).padding(start = 1.dp, end = 1.dp, top = 3.dp, bottom = 4.dp)
                    .semantics { contentDescription = category.label },
                size = if (narrow) 9 else 10,
                bold = active,
                color = if (active) R.color.mailbox_stamp else R.color.mailbox_meta,
            )
        }
    }
}

@Composable
private fun MailboxItem(
    modifier: GlanceModifier,
    row: MailboxRow,
    size: WidgetSize,
    fontScale: Float,
    action: Action,
    quickAction: Action?,
) {
    Row(modifier, verticalAlignment = Alignment.CenterVertically) {
        val short = size == WidgetSize.WIDE_SHORT
        val strip = size == WidgetSize.STRIP
        Box(
            modifier = GlanceModifier.defaultWeight().fillMaxHeight().clickable(action),
            contentAlignment = Alignment.CenterStart,
        ) {
            Column(GlanceModifier.padding(vertical = if (short) 0.dp else 2.dp)) {
                val title = if (short && row.summary.isNotBlank()) "${row.title} · ${row.summary}" else row.title
                MailText(title, size = if (size.isWide) 12 else 11, bold = true, lines = if (strip) 2 else 1)
                if (!short && !strip && row.summary.isNotBlank() && (fontScale < 1.5f || size == WidgetSize.WIDE_TALL)) {
                    MailText(row.summary, size = 10, color = R.color.mailbox_meta)
                }
            }
        }
        if (quickAction != null) {
            Spacer(GlanceModifier.width(4.dp))
            Box(
                modifier = GlanceModifier.fillMaxHeight().width(if (size.isWide) 58.dp else 49.dp)
                    .clickable(quickAction),
                contentAlignment = Alignment.CenterEnd,
            ) {
                MailText(
                    "✓ 已看",
                    modifier = GlanceModifier.background(ImageProvider(R.drawable.mailbox_chip))
                        .padding(horizontal = 4.dp, vertical = 1.dp),
                    size = if (size.isWide) 11 else 10, bold = true, color = R.color.mailbox_stamp,
                )
            }
        }
    }
}

@Composable
private fun MailboxFooter(context: Context, state: CompanionState, id: Int, size: WidgetSize) {
    Rule()
    val time = state.lastSyncAt?.let { shortClock(it) }
    val strip = size == WidgetSize.STRIP
    val status = when {
        state.scopeKey == null -> "待配对"
        state.status == SyncStatus.OFFLINE && time != null && size.isWide ->
            "上次 $time · ${state.message ?: "离线"}"
        state.status == SyncStatus.OFFLINE && time != null -> if (strip) "缓存\n$time" else "缓存 $time"
        state.message != null -> state.message.orEmpty()
        state.status == SyncStatus.CONNECTING -> "正在同步"
        time == null -> "等待同步"
        strip -> time
        else -> "同步 $time"
    }
    Row(
        modifier = GlanceModifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        val refresh = when {
            state.scopeKey == null -> actionStartActivity(Intent(context, MainActivity::class.java))
            else -> actionRunCallback<RefreshMailbox>()
        }
        MailText(
            status, modifier = GlanceModifier.defaultWeight().clickable(refresh)
                .semantics {
                    contentDescription = if (state.scopeKey == null) "打开 Collie 配对" else "${status.replace('\n', ' ')}，刷新信箱"
                },
            size = if (size.isWide) 10 else 9, color = R.color.mailbox_meta, family = FontFamily.Monospace,
            lines = if (strip) 2 else 1,
        )
        Box(
            modifier = GlanceModifier
                .width(if (size == WidgetSize.STRIP) 30.dp else 48.dp)
                .height(if (size == WidgetSize.WIDE_SHORT) 22.dp else 28.dp)
                .clickable(actionStartActivity(WidgetConfigActivity.intent(context, id)))
                .semantics { contentDescription = "配置信箱" },
            contentAlignment = Alignment.CenterEnd,
        ) {
            Image(ImageProvider(R.drawable.mailbox_envelope), contentDescription = null, modifier = GlanceModifier.size(14.dp))
        }
    }
}

@Composable
private fun Rule() {
    Spacer(GlanceModifier.fillMaxWidth().height(0.75.dp).background(R.color.mailbox_rule))
}

@Composable
private fun MailText(
    text: String,
    modifier: GlanceModifier = GlanceModifier,
    size: Int = 12,
    @ColorRes color: Int = R.color.mailbox_ink,
    bold: Boolean = false,
    family: FontFamily = FontFamily.SansSerif,
    lines: Int = 1,
) {
    Text(
        text, modifier = modifier, maxLines = lines,
        style = TextStyle(
            color = LocalTextPalette.current.getValue(color), fontSize = size.sp,
            fontWeight = if (bold) FontWeight.Bold else FontWeight.Normal,
            fontFamily = family,
        ),
    )
}

private fun mailboxTextPalette(context: Context): Map<Int, ColorProvider> {
    fun themed(nightMode: Int): Context =
        context.createConfigurationContext(Configuration().apply { uiMode = nightMode })

    val day = themed(Configuration.UI_MODE_NIGHT_NO)
    val night = themed(Configuration.UI_MODE_NIGHT_YES)
    return listOf(R.color.mailbox_ink, R.color.mailbox_meta, R.color.mailbox_stamp).associateWith { color ->
        ColorProvider(day = Color(day.getColor(color)), night = Color(night.getColor(color)))
    }
}
