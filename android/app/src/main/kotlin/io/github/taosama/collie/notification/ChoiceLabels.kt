package io.github.taosama.collie.notification

/**
 * Copy shaping for the island-style decision surfaces.
 *
 * Hub decision summaries are prose that may carry a markdown table tail
 * (`话题+目标方案三选一，推荐… | 方向 | 选项 | …`) and option labels often carry
 * a recommendation suffix (`B 一期：任务面板加目标（推荐）`). Notification
 * headlines and short buttons must stay on the crisp lead text.
 */

private val parenthesized = Regex("[（(][^（）()]*[）)]")
private val whitespace = Regex("\\s+")
private val clauseBreak = Regex("[，,。；;（(]")
private const val MAX_CHOICE_CODE_POINTS = 8

/**
 * Short button label for a raw decision option. Strips parenthesized notes, keeps the text after
 * the last colon, collapses whitespace and truncates to [MAX_CHOICE_CODE_POINTS] code points.
 * Returns null for blank input so callers can fall back to an acknowledged label.
 */
internal fun shortChoiceLabel(choice: String?): String? {
    val raw = choice?.trim().orEmpty()
    if (raw.isBlank()) return null
    val withoutNotes = raw.replace(parenthesized, "").replace(whitespace, " ").trim()
    if (withoutNotes.isBlank()) return null
    val lastColon = maxOf(withoutNotes.lastIndexOf('：'), withoutNotes.lastIndexOf(':'))
    val afterColon = if (lastColon >= 0) withoutNotes.substring(lastColon + 1) else withoutNotes
    val label = afterColon.replace(whitespace, " ").trim().ifBlank { withoutNotes }
    val codePoints = label.codePoints().toArray()
    return if (codePoints.size > MAX_CHOICE_CODE_POINTS) {
        String(codePoints, 0, MAX_CHOICE_CODE_POINTS) + "…"
    } else {
        label
    }
}

/**
 * One-line headline for a decision card: the first clause of the summary's lead segment (before
 * any table separator), falling back to the associated task title and then the task name.
 */
internal fun decisionHeadline(summary: String?, taskTitle: String?, task: String?): String {
    val lead = cleanDecisionSummary(summary)
    val clause = lead.split(clauseBreak).firstOrNull { it.isNotBlank() }?.trim().orEmpty()
    if (clause.isNotBlank()) return clause
    return taskTitle?.trim()?.takeIf { it.isNotBlank() }
        ?: task?.trim()?.takeIf { it.isNotBlank() }
        ?: lead
}

/**
 * Card body text: the summary segment before the first table separator (`|` / `｜`), with
 * whitespace collapsed. Falls back to the whole collapsed summary when no separator exists.
 */
internal fun cleanDecisionSummary(summary: String?): String {
    val raw = summary.orEmpty()
    val lead = raw.split('|', '｜').firstOrNull { it.isNotBlank() }?.trim().orEmpty()
    val collapsed = lead.replace(whitespace, " ").trim()
    return collapsed.ifBlank { raw.replace(whitespace, " ").trim() }
}
