package io.github.taosama.collie.sync

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.buffer
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.drop
import kotlinx.coroutines.flow.runningFold
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import java.io.IOException
import kotlin.random.Random
import kotlin.time.TimeSource

private const val AUTH_RECHECK_MILLIS = 5 * 60_000L

internal data class ActiveNetwork(
    val network: Network,
    val validated: Boolean,
    val blocked: Boolean = false,
)

internal enum class ObservedNetwork { ABSENT, BLOCKED, UNVALIDATED, VALIDATED }

internal sealed interface NetworkEvent {
    data object InitialOffline : NetworkEvent
    data class Available(val network: Network) : NetworkEvent
    data class CapabilitiesChanged(val network: Network, val validated: Boolean) : NetworkEvent
    data class BlockedChanged(val network: Network, val blocked: Boolean) : NetworkEvent
    data class Lost(val network: Network) : NetworkEvent
}

/**
 * Sequential reducer for default-network callbacks. Callback parameters are the sole source of
 * truth (no synchronous ConnectivityManager queries), and stale events for superseded networks
 * are ignored.
 */
internal fun reduceNetworkState(current: ActiveNetwork?, event: NetworkEvent): ActiveNetwork? = when (event) {
    NetworkEvent.InitialOffline -> current
    is NetworkEvent.Available -> {
        if (current?.network == event.network) current
        else ActiveNetwork(event.network, validated = false, blocked = false)
    }
    is NetworkEvent.CapabilitiesChanged -> {
        if (current?.network != event.network) current
        else current.copy(validated = event.validated)
    }
    is NetworkEvent.BlockedChanged -> {
        if (current?.network != event.network) current
        else current.copy(blocked = event.blocked)
    }
    is NetworkEvent.Lost -> {
        if (current?.network == event.network) null else current
    }
}

internal suspend fun CompanionRuntime.observeForeground(
    context: Context,
    visible: Flow<Boolean>,
    paired: Flow<PairedSession?>,
) {
    combine(visible, paired, defaultNetwork(context)) { foreground, session, network ->
        observedNetwork.value = when {
            network == null -> ObservedNetwork.ABSENT
            network.blocked -> ObservedNetwork.BLOCKED
            network.validated -> ObservedNetwork.VALIDATED
            else -> ObservedNetwork.UNVALIDATED
        }
        session?.let { ForegroundConnection(it, foreground, network) }
    }.distinctUntilChanged().collectLatest { connection ->
        if (connection == null || !connection.visible) return@collectLatest
        api.rotateSyncTransport()
        cancelReadSync()
        if (connection.network == null || connection.network.blocked) {
            markOffline(connection.session)
        } else {
            stayConnected(connection.session)
        }
    }
}

private data class ForegroundConnection(
    val session: PairedSession,
    val visible: Boolean,
    val network: ActiveNetwork?,
)

internal fun defaultNetwork(context: Context): Flow<ActiveNetwork?> = callbackFlow {
    val manager = requireNotNull(context.getSystemService(ConnectivityManager::class.java))
    val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            trySend(NetworkEvent.Available(network))
        }

        override fun onCapabilitiesChanged(network: Network, networkCapabilities: NetworkCapabilities) {
            val validated = networkCapabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)
            trySend(NetworkEvent.CapabilitiesChanged(network, validated))
        }

        override fun onBlockedStatusChanged(network: Network, blocked: Boolean) {
            trySend(NetworkEvent.BlockedChanged(network, blocked))
        }

        override fun onLost(network: Network) {
            trySend(NetworkEvent.Lost(network))
        }
    }
    val initial = manager.activeNetwork
    trySend(if (initial != null) NetworkEvent.Available(initial) else NetworkEvent.InitialOffline)
    manager.registerDefaultNetworkCallback(callback)
    if (initial != null && manager.activeNetwork == null) {
        trySend(NetworkEvent.Lost(initial))
    }
    awaitClose { manager.unregisterNetworkCallback(callback) }
}
    .buffer(Channel.UNLIMITED)
    .runningFold(null as ActiveNetwork?, ::reduceNetworkState)
    .drop(1)
    .distinctUntilChanged()

private suspend fun CompanionRuntime.stayConnected(session: PairedSession) {
    val backoff = ReconnectBackoff()
    while (paired.value === session) {
        val window = TimeSource.Monotonic.markNow()
        try {
            api.verifySession(session.credentials)
            requestSync()
            withTimeoutOrNull(AUTH_RECHECK_MILLIS) {
                coroutineScope {
                    var overviewJob: kotlinx.coroutines.Job? = null
                    var legacyTasksJob: kotlinx.coroutines.Job? = null
                    val taskVersions = TaskVersionDebouncer(
                        scope = this,
                        initialSeen = session.seenTasksVersion,
                        onSeen = {
                            session.seenTasksVersion = true
                            legacyTasksJob?.cancel()
                            legacyTasksJob = null
                        },
                    ) {
                        syncTasksAndCompleted(session)
                    }
                    try {
                        api.events(session.credentials).collect { event ->
                            hubStreamScope.value = session.scope
                            when (event.type) {
                                "super", "state" -> {
                                    val feed = if (event.type == "super") Feed.SUPER else Feed.STATE
                                    val version = nextVersion(session)
                                    apply(session, version, mapOf(feed to projectPayload(feed, event.data)))
                                }
                                "tasks-version" -> {
                                    taskVersions.onVersion(event.data.optString("version"))
                                }
                            }
                            if (event.type != "ping" && event.type != "tasks-version") {
                                if (!taskVersions.seenTasksVersion && legacyTasksJob?.isActive != true) {
                                    legacyTasksJob = launch {
                                        delay(OVERVIEW_FALLBACK_INTERVAL_MILLIS)
                                        if (!taskVersions.seenTasksVersion) {
                                            syncTasksAndCompleted(session)
                                        }
                                    }
                                }
                                if (overviewJob?.isActive != true) {
                                    overviewJob = launch {
                                        delay(OVERVIEW_STEADY_INTERVAL_MILLIS)
                                        requestSync()
                                    }
                                }
                            }
                        }
                    } finally {
                        hubStreamScope.value = null
                        taskVersions.cancel()
                        legacyTasksJob?.cancel()
                        overviewJob?.cancel()
                    }
                }
                throw IOException("The Hub closed the event stream")
            }
            // Periodic authorization catches revocations on otherwise quiet streams.
            backoff.reset()
            continue
        } catch (error: IOException) {
            if (handleConnectionError(session, error)) return
        }
        delay(backoff.next(window.elapsedNow().inWholeMilliseconds, Random.nextDouble()))
    }
}
