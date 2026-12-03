package io.github.taosama.collie.sync

import io.github.taosama.collie.data.PendingDecision
import java.time.Duration
import java.time.Instant

internal object SyncPolicy {
    private val checkLifetime = Duration.ofSeconds(120)

    fun checkIsFresh(now: Instant, fetchedAt: Instant?): Boolean =
        fetchedAt != null && !fetchedAt.isAfter(now) && now < fetchedAt.plus(checkLifetime)

    fun allowsCheck(decision: PendingDecision?): Boolean =
        decision?.canAcknowledge == true

    fun backoffMillis(attempt: Int, jitter: Double): Long =
        (1_000L shl attempt.coerceIn(0, 6)).let { (it * (0.8 + 0.4 * jitter)).toLong() }
            .coerceIn(1_000, 60_000)

    fun settleStatus(status: Int): Boolean = status == 404 || status == 409
}

internal class FeedVersions {
    private var sequence = 0L
    private val last = mutableMapOf<Feed, Long>()

    fun start(): Long = ++sequence

    fun accepts(feed: Feed, version: Long): Boolean {
        if (version < (last[feed] ?: 0L)) return false
        last[feed] = version
        return true
    }
}

internal class ReconnectBackoff {
    private var attempt = 0

    fun reset() {
        attempt = 0
    }

    fun next(connectedMillis: Long, jitter: Double): Long {
        if (connectedMillis >= 45_000) reset()
        return SyncPolicy.backoffMillis(attempt, jitter).also { attempt = (attempt + 1).coerceAtMost(6) }
    }
}
