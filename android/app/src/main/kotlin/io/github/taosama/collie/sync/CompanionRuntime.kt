package io.github.taosama.collie.sync

import android.content.Context
import android.net.ConnectivityManager
import android.util.Log
import io.github.taosama.collie.data.CredentialStore
import io.github.taosama.collie.data.Dashboard
import io.github.taosama.collie.data.HubApi
import io.github.taosama.collie.data.HubCredentials
import io.github.taosama.collie.data.HubHttpException
import io.github.taosama.collie.notification.LiveNotifications
import io.github.taosama.collie.widget.updateMailboxWidgets
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.async
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONArray
import org.json.JSONObject
import java.io.IOException
import java.security.MessageDigest
import java.time.Duration
import java.time.Instant
import java.util.HexFormat

enum class SyncStatus { UNPAIRED, CONNECTING, SYNCED, OFFLINE }

data class CompanionState(
    val dashboard: Dashboard = Dashboard(),
    val origin: String? = null,
    val status: SyncStatus = SyncStatus.UNPAIRED,
    val lastSyncAt: Instant? = null,
    val message: String? = null,
    val scopeKey: String? = null,
    val busy: Boolean = true,
)

internal class PairedSession(val credentials: HubCredentials) {
    val scope: String = MessageDigest.getInstance("SHA-256")
        .digest((credentials.origin + "\n" + credentials.deviceId + "\n" + credentials.token).encodeToByteArray())
        .let { HexFormat.of().formatHex(it) }
    val versions = FeedVersions()
    var snapshot = CachedSnapshot(emptyMap(), null)
    var activeSchedule: Boolean? = null
    val checks = CheckInFlight()
    val settled = mutableSetOf<String>()
}

class CompanionRuntime(private val context: Context) {
    internal val appScope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    internal val api = HubApi()
    internal val fetch = HubSnapshotSync(api)
    private val credentials = CredentialStore(context)
    private val cache = SnapshotCache(context)
    private val auth = Mutex()
    private val lock = Mutex()
    private val firstLoad = CompletableDeferred<Unit>()
    private val mutableState = MutableStateFlow(CompanionState())
    val state = mutableState.asStateFlow()
    internal val paired = MutableStateFlow<PairedSession?>(null)
    private val visible = MutableStateFlow(false)
    private val surfaceChanges = MutableStateFlow(0L)
    private var surfaceTimer: Job? = null
    private val work = SyncWork(context)
    private val refreshLock = Mutex()
    private val directRefresh = Mutex()
    val notifications = LiveNotifications(context)

    init {
        appScope.launch { restore() }
        appScope.launch {
            surfaceChanges.collectLatest {
                awaitReady()
                renderSurfaces()
            }
        }
        appScope.launch {
            notifications.settings.collect { refreshSurfaces() }
        }
        appScope.launch { observeForeground(context, visible, paired) }
    }

    suspend fun awaitReady() = firstLoad.await()

    private suspend fun restore() {
        val saved = try {
            credentials.load()
        } catch (error: Exception) {
            Log.w(TAG, "Could not restore the Hub credentials", error)
            null
        }
        lock.withLock {
            if (saved == null) {
                clearCache()
                work.cancelSyncWork()
                notifications.forgetSession()
                mutableState.value = CompanionState(busy = false)
            } else {
                val session = PairedSession(saved)
                session.snapshot = try {
                    cache.read(session.scope) ?: session.snapshot
                } catch (error: Exception) {
                    Log.w(TAG, "Could not restore the Hub snapshot", error)
                    clearCache()
                    session.snapshot
                }
                paired.value = session
                val online = context.getSystemService(ConnectivityManager::class.java)?.activeNetwork != null
                publish(session, if (online) SyncStatus.CONNECTING else SyncStatus.OFFLINE)
            }
            firstLoad.complete(Unit)
            refreshSurfaces()
        }
    }

    suspend fun pair(origin: String, code: String, name: String) = withContext(Dispatchers.IO) {
        awaitReady()
        auth.withLock {
            check(paired.value == null) { "请先解除当前配对" }
            lock.withLock { mutableState.value = CompanionState(busy = true) }
            try {
                val result = api.pair(origin, code, name)
                lock.withLock {
                    credentials.save(result)
                    clearCache()
                    val session = PairedSession(result)
                    paired.value = session
                    publish(session, SyncStatus.CONNECTING)
                    work.queue(session.scope)
                }
            } finally {
                withContext(NonCancellable) {
                    lock.withLock {
                        mutableState.value = mutableState.value.copy(busy = false)
                        refreshSurfaces()
                    }
                }
            }
        }
    }

    suspend fun unpair(localOnly: Boolean = false) = withContext(Dispatchers.IO) {
        awaitReady()
        auth.withLock {
            val session = paired.value ?: return@withLock
            if (!localOnly) {
                try {
                    api.revoke(session.credentials)
                } catch (error: HubHttpException) {
                    if (error.status != 401 && error.status != 404) throw error
                }
            }
            invalidate(session, if (localOnly) "本机已解绑，请在 Hub 的设备页撤销此设备" else "已解除配对")
        }
    }

    fun setForeground(isVisible: Boolean) {
        visible.value = isVisible
        if (isVisible) refreshSurfaces()
    }

    fun requestSync() {
        appScope.launch {
            awaitReady()
            val session = paired.value ?: return@launch
            if (!directRefresh.tryLock()) return@launch
            try {
                if (!refresh(session.scope) && paired.value === session) work.queue(session.scope)
            } finally {
                directRefresh.unlock()
            }
        }
    }

    fun refreshSurfaces() {
        synchronized(surfaceChanges) { surfaceChanges.value += 1 }
    }

    internal suspend fun refresh(expectedScope: String): Boolean {
        awaitReady()
        return refreshLock.withLock {
            val session = paired.value?.takeIf { it.scope == expectedScope }
            if (session == null) {
                work.cancel(expectedScope)
                return@withLock true
            }
            try {
                val core = nextVersion(session)
                val overview = nextVersion(session)
                val results = withTimeoutOrNull(36_000L) {
                    coroutineScope {
                        val overviewRead = async { fetch.readOverview(session.credentials) }
                        apply(session, core, fetch.readCore(session.credentials))
                        apply(session, overview, overviewRead.await())
                        val details = nextVersion(session)
                        withTimeoutOrNull(6_000L) {
                            apply(session, details, fetch.readDetails(session.credentials, state.value.dashboard))
                        }
                    }
                    true
                } ?: false
                if (!results) markOffline(session)
                results
            } catch (error: IOException) {
                handleConnectionError(session, error)
            }
        }
    }

    internal suspend fun nextVersion(session: PairedSession): Long = lock.withLock { session.versions.start() }

    internal suspend fun apply(
        session: PairedSession,
        version: Long,
        payloads: Map<Feed, JSONObject>,
    ) = lock.withLock {
        if (paired.value !== session) return@withLock
        val changes = payloads.filterKeys { session.versions.accepts(it, version) }
        if (changes.isEmpty()) return@withLock
        val at = Instant.now()
        val feeds = session.snapshot.feeds.toMutableMap()
        changes.forEach { (feed, payload) ->
            val value = if (feed == Feed.SUPER) discardSettled(payload, session.settled) else payload
            feeds[feed] = Sample(value, at)
        }
        val newGoodState = changes[Feed.STATE]?.takeIf { it.optBoolean("ok") }
        save(session, CachedSnapshot(
            feeds,
            newGoodState ?: session.snapshot.goodState,
            if (newGoodState != null) at else session.snapshot.goodStateAt,
        ))
        val status = if (Feed.SUPER in changes || changes[Feed.STATE]?.optBoolean("ok") == true) {
            SyncStatus.SYNCED
        } else state.value.status
        publish(session, status)
    }

    internal suspend fun markOffline(session: PairedSession) = lock.withLock {
        if (paired.value === session && mutableState.value.status != SyncStatus.OFFLINE) {
            publish(session, SyncStatus.OFFLINE)
        }
    }

    internal suspend fun handleConnectionError(session: PairedSession, error: IOException): Boolean {
        if (error is HubHttpException && error.status == 401) {
            invalidate(session, "配对已失效，请重新配对")
            return true
        }
        markOffline(session)
        return false
    }

    suspend fun acknowledge(id: String, expectedScope: String) {
        awaitReady()
        val session = paired.value?.takeIf { it.scope == expectedScope } ?: return
        val locked = lock.withLock { paired.value === session && session.checks.begin(id) }
        if (!locked) return
        try {
            val result = withTimeoutOrNull(ACK_TIMEOUT_MILLIS) { performCheck(session, id) }
            if (result == null) {
                message(session, "结果待核对，下次同步会重新确认")
                work.queue(session.scope)
            }
        } finally {
            withContext(NonCancellable) {
                lock.withLock { session.checks.end(id) }
            }
        }
    }

    private suspend fun performCheck(session: PairedSession, id: String) {
        if (paired.value !== session) return
        val dashboard = state.value.dashboard
        if (!SyncPolicy.allowsCheck(dashboard.pending.find { it.id == id })) return
        val protocol = CheckProtocol(
            readDecision = { api.get(session.credentials, "/api/super/decision", mapOf("id" to it)) },
            refreshPending = { target ->
                refreshPending(session)
                state.value.dashboard.pending.any { it.id == target }
            },
            postCheck = { api.post(session.credentials, "/api/super/decide", JSONObject().put("id", it)) },
            isCurrent = { paired.value === session },
        )
        try {
            val result = protocol.run(id, SyncPolicy.checkIsFresh(Instant.now(), dashboard.pendingFetchedAt))
            when (result) {
                CheckResult.ACKNOWLEDGED -> {
                    settle(session, id)
                    work.queue(session.scope)
                }
                CheckResult.UNVERIFIED -> {
                    markOffline(session)
                    message(session, result.message)
                    work.queue(session.scope)
                }
                CheckResult.SESSION_CHANGED -> Unit
                else -> message(session, result.message)
            }
        } catch (error: HubHttpException) {
            handleConnectionError(session, error)
        }
    }

    private suspend fun refreshPending(session: PairedSession) {
        val version = nextVersion(session)
        val pending = fetch.read(session.credentials, Feed.SUPER)
        apply(session, version, mapOf(Feed.SUPER to pending))
    }

    private suspend fun settle(session: PairedSession, id: String) = lock.withLock {
        if (paired.value !== session) return@withLock
        session.settled.add(id)
        session.versions.accepts(Feed.SUPER, session.versions.start())
        val feeds = session.snapshot.feeds.toMutableMap()
        feeds[Feed.SUPER]?.let { previous ->
            feeds[Feed.SUPER] = previous.copy(payload = discardSettled(previous.payload, session.settled))
        }
        save(session, session.snapshot.copy(feeds = feeds))
        publish(session, SyncStatus.SYNCED, "已看")
    }

    private suspend fun message(session: PairedSession, text: String) = lock.withLock {
        if (paired.value === session) {
            mutableState.value = mutableState.value.copy(message = text)
            refreshSurfaces()
        }
    }

    private suspend fun invalidate(session: PairedSession, text: String) = lock.withLock {
        if (paired.value !== session) return@withLock
        paired.value = null
        var message = text
        try {
            credentials.clear()
        } catch (error: Exception) {
            Log.e(TAG, "Could not delete the Hub credentials", error)
            message = "无法删除本机凭证，请在 Hub 撤销此设备"
        }
        clearCache()
        work.cancel(session.scope)
        notifications.forgetSession()
        mutableState.value = CompanionState(message = message, busy = false)
        refreshSurfaces()
    }

    private fun save(session: PairedSession, snapshot: CachedSnapshot) {
        try {
            cache.write(session.scope, snapshot)
        } catch (error: IOException) {
            Log.w(TAG, "Could not persist the Hub snapshot", error)
        }
        session.snapshot = snapshot
    }

    private fun clearCache() {
        try {
            cache.clear()
        } catch (error: IOException) {
            Log.w(TAG, "Could not delete the Hub snapshot", error)
        }
    }

    private fun publish(session: PairedSession, status: SyncStatus, message: String? = null) {
        val dashboard = session.snapshot.project()
        mutableState.value = CompanionState(
            dashboard = dashboard,
            origin = session.credentials.origin,
            status = status,
            lastSyncAt = dashboard.pendingFetchedAt,
            message = message,
            scopeKey = session.scope,
            busy = false,
        )
        val active = dashboard.pending.isNotEmpty() || dashboard.blocked.isNotEmpty() ||
            dashboard.leaders.any { it.active && it.parent.isBlank() } || dashboard.tasks.any { it.long && it.status == "work" }
        if (active != session.activeSchedule) {
            work.periodic(session.scope, active)
            session.activeSchedule = active
        }
        refreshSurfaces()
    }

    internal suspend fun renderSurfaces() {
        lock.withLock {
            val current = state.value
            val scope = current.scopeKey
            val deadline = if (scope == null) {
                notifications.clear()
                null
            } else {
                notifications.render(current.dashboard, scope)
            }
            surfaceTimer?.cancel()
            surfaceTimer = deadline?.let {
                appScope.launch {
                    delay(Duration.between(Instant.now(), it).toMillis().coerceAtLeast(100))
                    refreshSurfaces()
                }
            }
        }
        try {
            updateMailboxWidgets(context)
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            Log.w(TAG, "Could not update the widgets", error)
        }
    }

    private companion object {
        const val TAG = "CollieSync"
        const val ACK_TIMEOUT_MILLIS = 8_000L
    }
}

internal class CheckInFlight {
    private val ids = mutableSetOf<String>()
    fun begin(id: String) = ids.add(id)
    fun end(id: String) = ids.remove(id)
}

private fun discardSettled(payload: JSONObject, ids: Set<String>): JSONObject {
    val pending = payload.optJSONArray("pending") ?: return payload
    if (ids.isEmpty()) return payload
    val remaining = JSONArray()
    for (index in 0 until pending.length()) {
        val item = pending.optJSONObject(index) ?: continue
        if (item.optString("id") !in ids) remaining.put(item)
    }
    return JSONObject(payload.toString()).put("pending", remaining)
}
