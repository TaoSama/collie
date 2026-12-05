package io.github.taosama.collie.notification

import android.content.Context
import androidx.annotation.StringRes
import io.github.taosama.collie.R

private const val MAX_TITLE_LENGTH = 42
private const val MAX_SUMMARY_LENGTH = 120
// The expanded island carrier shows the subtitle on one second line; keep it to a compact
// single-ish line so the system template never grows a multi-line description block.
private const val MAX_SUBTITLE_LENGTH = 48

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
        NoticeKind.Session -> R.string.home_session_source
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

/**
 * Second line of the expanded island carrier for a running task: the task's own subtitle
 * ([Notice.summary]) collapsed to one line and hard-truncated. The global four-counter capsule
 * stays on the collapsed island pill (`shortCriticalText`) and the lock-screen public version;
 * the expanded card must lead with the task subtitle instead of repeating "N 进行中".
 *
 * Notices without a usable summary fall back to the shared visible body (the measured progress
 * description for workflow cards, or the generic running/attention copy).
 */
internal fun Notice.islandSubtitle(): NoticeText {
    val subtitle = compactSingleLine(summary, MAX_SUBTITLE_LENGTH)
    if (subtitle.isNotEmpty()) return NoticeText.Literal(subtitle)
    return visibleCopy(stale = false).body
}

/** Collapse whitespace runs to single spaces, trim, and truncate to at most [limit] code points. */
private fun compactSingleLine(value: String, limit: Int): String {
    val line = value.replace(inlineWhitespace, " ").trim()
    if (line.codePointCount(0, line.length) <= limit) return line
    return line.substring(0, line.offsetByCodePoints(0, limit - 1)) + "…"
}
