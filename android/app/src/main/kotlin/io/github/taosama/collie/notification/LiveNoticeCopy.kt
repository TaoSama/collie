package io.github.taosama.collie.notification

import android.content.Context
import androidx.annotation.StringRes
import io.github.taosama.collie.R

private const val MAX_SHORT_CRITICAL_LENGTH = 7
private const val MAX_STATUS_COUNT = 99
private const val MAX_TITLE_LENGTH = 42
private const val MAX_SUMMARY_LENGTH = 120

internal sealed interface NoticeText {
    fun resolve(context: Context): String

    data class Resource(@get:StringRes val id: Int, val args: List<Any> = emptyList()) : NoticeText {
        override fun resolve(context: Context): String = context.getString(id, *args.toTypedArray())
    }

    data class Literal(val text: String) : NoticeText {
        override fun resolve(context: Context) = text
    }
}

internal data class NoticeCopy(val title: NoticeText, val body: NoticeText)

private fun text(@StringRes id: Int, vararg args: Any) = NoticeText.Resource(id, args.toList())

internal fun Notice.shortCriticalText(stale: Boolean): NoticeText.Resource {
    if (stale) return text(R.string.notification_short_stale)
    return when (kind) {
        NoticeKind.Decision, NoticeKind.Session -> when {
            count == 1 && kind == NoticeKind.Session -> text(R.string.notification_short_session)
            count > MAX_STATUS_COUNT -> text(R.string.notification_short_many_attention)
            else -> text(R.string.notification_short_attention, count)
        }
        NoticeKind.Workflow -> requireNotNull(progress).let {
            val digits = it.completed.toString().length + it.total.toString().length
            if (digits + 1 <= MAX_SHORT_CRITICAL_LENGTH) {
                text(R.string.notification_short_fraction, it.completed, it.total)
            } else {
                text(R.string.notification_short_percent, it.percent)
            }
        }
        NoticeKind.LongTask -> text(R.string.notification_short_running)
        NoticeKind.Running -> when {
            count == 1 -> text(R.string.notification_short_running)
            count > MAX_STATUS_COUNT -> text(R.string.notification_short_many_running)
            else -> text(R.string.notification_short_running_count, count)
        }
    }
}

internal fun Notice.publicCopy(stale: Boolean) = NoticeCopy(
    title = text(R.string.notification_brand),
    body = when {
        stale -> text(R.string.notification_stale_short_description)
        kind == NoticeKind.Session && count == 1 -> text(R.string.notification_public_session)
        kind.requiresAttention -> text(R.string.notification_public_attention, count)
        else -> text(R.string.notification_public_running)
    },
)

internal fun Notice.visibleCopy(stale: Boolean): NoticeCopy {
    if (stale) return NoticeCopy(
        title = text(R.string.notification_stale_title),
        body = text(R.string.notification_stale_description),
    )
    val fallbackTitle = when (kind) {
        NoticeKind.Decision -> R.string.notification_brand
        NoticeKind.Session -> R.string.notification_short_session
        NoticeKind.Workflow -> R.string.notification_workflow
        NoticeKind.LongTask, NoticeKind.Running -> R.string.notification_running
    }
    val fallbackSummary = when {
        kind.requiresAttention -> R.string.notification_look
        leaderState == "creating" || leaderState == "booting" -> R.string.notification_launching
        leaderState == "ready" -> R.string.notification_session_starting
        leaderState == "activating" -> R.string.notification_session_verifying
        leaderState == "uncertain" -> R.string.notification_session_uncertain
        else -> R.string.notification_running
    }
    return NoticeCopy(
        title = title.oneLine(MAX_TITLE_LENGTH, fallbackTitle),
        body = progress?.description() ?: summary.oneLine(MAX_SUMMARY_LENGTH, fallbackSummary),
    )
}

private fun MeasuredProgress.description(): NoticeText.Resource = when {
    unit == ProgressUnit.ChildSessions -> text(R.string.notification_child_progress, completed, total)
    failed > 0 -> text(R.string.notification_workflow_progress_failed, completed, total, failed)
    else -> text(R.string.notification_workflow_progress, completed, total)
}

private val inlineWhitespace = Regex("[\\p{C}\\p{Z}\\s]+")

private fun String.oneLine(limit: Int, @StringRes fallback: Int): NoticeText {
    val line = replace(inlineWhitespace, " ").trim()
    if (line.isEmpty()) return text(fallback)
    if (line.codePointCount(0, line.length) <= limit) return NoticeText.Literal(line)
    return NoticeText.Literal(line.substring(0, line.offsetByCodePoints(0, limit - 1)) + "…")
}
