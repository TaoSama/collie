package io.github.taosama.collie.notification

import android.content.Context
import io.github.taosama.collie.R
import io.github.taosama.collie.data.CompanionStatusCounts

/** Visual tone of the compact status capsule. */
internal enum class CapsuleTone { Pending, Reply, Anomaly, Running, Idle }

internal data class StatusCapsule(val tone: CapsuleTone, val count: Int)

/**
 * Single priority order for every compact count surface (Xiaomi island shortCriticalText and
 * vivo SuperX 4101 capsule):
 * pending decision -> active reply -> exclusive anomaly (15m window) -> open tasks -> idle.
 */
internal fun selectStatusCapsule(
    counts: CompanionStatusCounts,
    exclusiveAnomalyCount: Int = 0,
): StatusCapsule = when {
    counts.pendingConfirm > 0 -> StatusCapsule(CapsuleTone.Pending, counts.pendingConfirm)
    counts.awaitingReply > 0 -> StatusCapsule(CapsuleTone.Reply, counts.awaitingReply)
    exclusiveAnomalyCount > 0 -> StatusCapsule(CapsuleTone.Anomaly, exclusiveAnomalyCount)
    counts.inProgress > 0 -> StatusCapsule(CapsuleTone.Running, counts.inProgress)
    else -> StatusCapsule(CapsuleTone.Idle, 0)
}

/** Compact count glyph for narrow capsule slots: values over 99 render as `99+`. */
internal fun compactCount(count: Int): String = if (count > 99) "99+" else count.toString()

/**
 * Label-first capsule copy shared across Xiaomi island and vivo SuperX 4101:
 * `待确认 N` / `待回复 N` / `异常 N` / `进行中 N` / `进行中 N（异常 M）` / `运行中`.
 */
internal fun statusCapsuleText(
    context: Context,
    counts: CompanionStatusCounts,
    exclusiveAnomalyCount: Int = 0,
    totalAnomalyCount: Int = exclusiveAnomalyCount,
): String {
    val capsule = selectStatusCapsule(counts, exclusiveAnomalyCount)
    return when (capsule.tone) {
        CapsuleTone.Pending -> context.getString(R.string.ka_capsule_pending, compactCount(capsule.count))
        CapsuleTone.Reply -> context.getString(R.string.ka_capsule_reply, compactCount(capsule.count))
        CapsuleTone.Anomaly -> context.getString(R.string.ka_capsule_anomaly, compactCount(capsule.count))
        CapsuleTone.Running -> {
            if (totalAnomalyCount > 0 && exclusiveAnomalyCount == 0) {
                context.getString(
                    R.string.ka_capsule_running_with_anomaly,
                    compactCount(capsule.count),
                    compactCount(totalAnomalyCount),
                )
            } else {
                context.getString(R.string.ka_capsule_running, compactCount(capsule.count))
            }
        }
        CapsuleTone.Idle -> context.getString(R.string.ka_capsule_idle)
    }
}
