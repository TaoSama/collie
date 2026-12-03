package io.github.taosama.collie.sync

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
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

internal suspend fun CompanionRuntime.observeForeground(
    context: Context,
    visible: Flow<Boolean>,
    paired: Flow<PairedSession?>,
) {
    combine(visible, paired, defaultNetwork(context)) { foreground, session, network ->
        session?.let { ForegroundConnection(it, foreground, network) }
    }.distinctUntilChanged().collectLatest { connection ->
        if (connection == null || !connection.visible) return@collectLatest
        if (connection.network == null) {
            markOffline(connection.session)
        } else {
            stayConnected(connection.session)
        }
    }
}

private data class ForegroundConnection(val session: PairedSession, val visible: Boolean, val network: Network?)

private fun defaultNetwork(context: Context): Flow<Network?> = callbackFlow {
    val manager = requireNotNull(context.getSystemService(ConnectivityManager::class.java))
    val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            trySend(network)
        }

        override fun onLost(network: Network) {
            trySend(manager.activeNetwork?.takeUnless { it == network })
        }
    }
    manager.registerDefaultNetworkCallback(callback)
    trySend(manager.activeNetwork)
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
