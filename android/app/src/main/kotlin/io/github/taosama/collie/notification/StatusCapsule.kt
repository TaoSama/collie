package io.github.taosama.collie.notification

import android.content.Context
import io.github.taosama.collie.R
import io.github.taosama.collie.data.CompanionStatusCounts

/** Visual tone of the compact status capsule / keep-alive count cell. */
internal enum class CapsuleTone { Pending, Reply, Running, Idle }

internal data class StatusCapsule(val tone: CapsuleTone, val count: Int)

/**
 * Single priority order for every compact count surface (SuperX capsule and the keep-alive bar):
 * a decision awaiting confirmation outranks a blocked session awaiting reply, which outranks open
 * tasks; when nothing is open the capsule shows the idle "运行中" state.
 */
internal fun selectStatusCapsule(counts: CompanionStatusCounts): StatusCapsule = when {
    counts.pendingConfirm > 0 -> StatusCapsule(CapsuleTone.Pending, counts.pendingConfirm)
    counts.awaitingReply > 0 -> StatusCapsule(CapsuleTone.Reply, counts.awaitingReply)
    counts.inProgress > 0 -> StatusCapsule(CapsuleTone.Running, counts.inProgress)
    else -> StatusCapsule(CapsuleTone.Idle, 0)
}

/** Compact count glyph for narrow capsule slots: values over 99 render as `99+`. */
internal fun compactCount(count: Int): String = if (count > 99) "99+" else count.toString()

/**
 * Localised capsule copy shared by the SuperX island status and the keep-alive bar header:
 * `N待确认` / `N待回复` / `N进行中` / `运行中`, driven by the same four web-aligned counters.
 */
internal fun statusCapsuleText(context: Context, counts: CompanionStatusCounts): String {
    val capsule = selectStatusCapsule(counts)
    return when (capsule.tone) {
        CapsuleTone.Pending -> context.getString(R.string.ka_capsule_pending, capsule.count)
        CapsuleTone.Reply -> context.getString(R.string.ka_capsule_reply, capsule.count)
        CapsuleTone.Running -> context.getString(R.string.ka_capsule_running, capsule.count)
        CapsuleTone.Idle -> context.getString(R.string.ka_capsule_idle)
    }
}
