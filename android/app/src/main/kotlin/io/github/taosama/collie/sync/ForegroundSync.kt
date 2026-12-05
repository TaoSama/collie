package io.github.taosama.collie.sync

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import java.io.IOException
import kotlin.random.Random
import kotlin.time.TimeSource

private const val AUTH_RECHECK_MILLIS = 5 * 60_000L
private const val OVERVIEW_INTERVAL_MILLIS = 10_000L

internal data class ActiveNetwork(
    val network: Network,
    val validated: Boolean,
    val blocked: Boolean = false,
)

internal suspend fun CompanionRuntime.observeForeground(
    context: Context,
    visible: Flow<Boolean>,
    paired: Flow<PairedSession?>,
) {
    combine(visible, paired, defaultNetwork(context)) { foreground, session, network ->
        session?.let { ForegroundConnection(it, foreground, network) }
    }.distinctUntilChanged().collectLatest { connection ->
        if (connection == null || !connection.visible) return@collectLatest
        if (connection.network == null || connection.network.blocked) {
            api.evictIdleConnections()
            markOffline(connection.session)
        } else {
            api.evictIdleConnections()
            stayConnected(connection.session)
        }
    }
}

private data class ForegroundConnection(
    val session: PairedSession,
    val visible: Boolean,
    val network: ActiveNetwork?,
)

private fun defaultNetwork(context: Context): Flow<ActiveNetwork?> = callbackFlow {
    val manager = requireNotNull(context.getSystemService(ConnectivityManager::class.java))
    var current: ActiveNetwork? = null

    fun snapshot(network: Network?, blocked: Boolean = false): ActiveNetwork? {
        if (network == null) return null
        val caps = manager.getNetworkCapabilities(network)
        val validated = caps?.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED) == true
        return ActiveNetwork(network, validated, blocked)
    }

    fun emit(next: ActiveNetwork?) {
        current = next
        trySend(next)
    }

    val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            emit(snapshot(network))
        }

        override fun onCapabilitiesChanged(network: Network, networkCapabilities: NetworkCapabilities) {
            val validated = networkCapabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)
            val blocked = current?.takeIf { it.network == network }?.blocked ?: false
            emit(ActiveNetwork(network, validated, blocked))
        }

        override fun onBlockedStatusChanged(network: Network, blocked: Boolean) {
            val validated = current?.takeIf { it.network == network }?.validated
                ?: (manager.getNetworkCapabilities(network)
                    ?.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED) == true)
            emit(ActiveNetwork(network, validated, blocked))
        }

        override fun onLost(network: Network) {
            emit(snapshot(manager.activeNetwork?.takeUnless { it == network }))
        }
    }
    manager.registerDefaultNetworkCallback(callback)
    emit(snapshot(manager.activeNetwork))
    awaitClose { manager.unregisterNetworkCallback(callback) }
}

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
                    api.events(session.credentials).collect { event ->
                        when (event.type) {
                            "super", "state" -> {
                                val feed = if (event.type == "super") Feed.SUPER else Feed.STATE
                                val version = nextVersion(session)
                                apply(session, version, mapOf(feed to projectPayload(feed, event.data)))
                            }
                        }
                        if (event.type != "ping" && overviewJob?.isActive != true) {
                            overviewJob = launch {
                                delay(OVERVIEW_INTERVAL_MILLIS)
                                requestSync()
                            }
                        }
                    }
                    overviewJob?.cancel()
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
