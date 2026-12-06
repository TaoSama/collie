package io.github.taosama.collie.sync

import io.github.taosama.collie.data.HubHttpException
import java.io.IOException
import java.time.Duration
import java.time.Instant
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

internal object SyncPolicy {
    private val checkLifetime = Duration.ofSeconds(120)

    fun checkIsFresh(now: Instant, fetchedAt: Instant?): Boolean =
        fetchedAt != null && !fetchedAt.isAfter(now) && now < fetchedAt.plus(checkLifetime)

    fun backoffMillis(attempt: Int, jitter: Double): Long =
        (1_000L shl attempt.coerceIn(0, 6)).let { (it * (0.8 + 0.4 * jitter)).toLong() }
            .coerceIn(1_000, 60_000)

    fun settleStatus(status: Int): Boolean = status == 404 || status == 409

    const val UNAUTHORIZED_RECHECK_DELAY_MILLIS = 3_000L

    /**
     * Re-checks a 401 after a short pause so a single transient auth glitch or misrouted proxy
     * response does not wipe local pairing credentials; only a second 401 confirms revocation.
     */
    suspend fun confirmSessionRevoked(
        delayMillis: Long = UNAUTHORIZED_RECHECK_DELAY_MILLIS,
        verifySession: suspend () -> Unit,
    ): Boolean {
        delay(delayMillis)
        return try {
            verifySession()
            false
        } catch (error: HubHttpException) {
            error.status == 401
        } catch (_: IOException) {
            false
        }
    }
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

/**
 * Serializes read-only sync triggers and coalesces bursts while active. Assigning [activeJob]
 * before starting a [CoroutineStart.LAZY] job and clearing/restarting inside [Job.invokeOnCompletion]
 * guarantees that cancelling before dispatch never strands a lock and eager completion never
 * overwrites a successor job reference.
 */
internal class ReadSyncQueue(
    private val scope: CoroutineScope,
    private val run: suspend () -> Unit,
) {
    private val lock = Any()
    private var queued = false
    private var activeJob: Job? = null

    fun request() {
        val toStart = synchronized(lock) {
            queued = true
            if (activeJob != null) return
            lateinit var launched: Job
            launched = scope.launch(start = CoroutineStart.LAZY) {
                while (true) {
                    val shouldRun = synchronized(lock) {
                        if (!queued) false else {
                            queued = false
                            true
                        }
                    }
                    if (!shouldRun) break
                    run()
                }
            }
            activeJob = launched
            launched.invokeOnCompletion {
                val restart = synchronized(lock) {
                    if (activeJob === launched) activeJob = null
                    queued && activeJob == null
                }
                if (restart) request()
            }
            launched
        }
        toStart.start()
    }

    fun cancel() {
        val job = synchronized(lock) {
            queued = false
            activeJob
        }
        job?.cancel()
    }
}
