package io.github.taosama.collie.notification

import java.util.Locale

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
    return truncateCodePoints(label, MAX_CHOICE_CODE_POINTS)
}

/**
 * Shapes button labels for all options on one decision card while ensuring two distinct options
 * never collapse to the same visible label.
 *
 * 1. Try [shortChoiceLabel] per option; if every label is distinct, keep the crisp short labels.
 * 2. On collision, keep any leading option prefix (e.g. `A：保留` vs `B：保留`) while still
 *    stripping parenthesized notes.
 * 3. If that still collides (e.g. differences live inside parentheses like `保留（只限本次）` vs
 *    `保留（长期）`), keep the collapsed raw text including parenthesized qualifiers.
 * 4. If labels still collide within the button budget (e.g. identical long prefixes), return null
 *    so callers omit direct-submit buttons and let tapping the card open the full decision screen.
 */
internal fun distinctChoiceLabels(choices: List<String?>, ackFallback: String): List<String>? {
    if (choices.isEmpty()) return emptyList()
    if (choices.size == 1) return listOf(shortChoiceLabel(choices.single()) ?: ackFallback)

    val short = choices.map { shortChoiceLabel(it) ?: ackFallback }
    if (areDistinct(short)) return short

    val withPrefix = choices.map { keepPrefixLabel(it) ?: ackFallback }
    if (areDistinct(withPrefix)) return withPrefix

    val withNotes = choices.map { rawCompactLabel(it) ?: ackFallback }
    if (areDistinct(withNotes)) return withNotes

    return null
}

private fun keepPrefixLabel(choice: String?): String? {
    val raw = choice?.trim().orEmpty()
    if (raw.isBlank()) return null
    val withoutNotes = raw.replace(parenthesized, "").replace(whitespace, " ").trim()
    if (withoutNotes.isBlank()) return null
    return truncateCodePoints(withoutNotes, MAX_CHOICE_CODE_POINTS)
}

private fun rawCompactLabel(choice: String?): String? {
    val collapsed = choice?.replace(whitespace, " ")?.trim().orEmpty()
    if (collapsed.isBlank()) return null
    return truncateCodePoints(collapsed, MAX_CHOICE_CODE_POINTS)
}

private fun truncateCodePoints(value: String, limit: Int): String {
    val codePoints = value.codePoints().toArray()
    return if (codePoints.size > limit) {
        String(codePoints, 0, limit) + "…"
    } else {
        value
    }
}

private fun areDistinct(labels: List<String>): Boolean =
    labels.map { it.lowercase(Locale.ROOT) }.distinct().size == labels.size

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
