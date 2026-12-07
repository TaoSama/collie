package io.github.taosama.collie.sync

import android.Manifest
import android.app.Application
import androidx.work.Configuration
import androidx.work.WorkManager
import io.github.taosama.collie.data.HubApi
import io.github.taosama.collie.data.HubCredentials
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import org.json.JSONArray
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import java.time.Instant
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], application = Application::class)
class SharedSuperReadTest {
    private val app get() = RuntimeEnvironment.getApplication()
    private var runtime: CompanionRuntime? = null

    @Before
    fun setUp() {
        shadowOf(app).grantPermissions(Manifest.permission.POST_NOTIFICATIONS)
        val idle = Executor { }
        if (!WorkManager.isInitialized()) {
            WorkManager.initialize(app, Configuration.Builder().setExecutor(idle).setTaskExecutor(idle).build())
        }
    }

    @After
    fun tearDown() {
        runtime?.appScope?.cancel()
    }

    private fun superPayload(ids: List<String>) = JSONObject().put(
        "pending",
        JSONArray(ids.map { id ->
            JSONObject().put("id", id).put("summary", "决策 $id")
                .put("options", JSONArray(listOf("继续", "取消")))
                .put("at", Instant.now().minusSeconds(30).toString())
        }),
    )

    @Test
    fun joiningStaleSharedRestReadCannotOverwriteNewerSseClear() = runBlocking {
        val restEntered = CountDownLatch(1)
        val releaseRest = CountDownLatch(1)
        val superCalls = AtomicInteger()

        val api = HubApi(
            OkHttpClient.Builder().addInterceptor { chain ->
                val req = chain.request()
                val ok = Response.Builder().request(req).protocol(Protocol.HTTP_1_1).code(200).message("OK")
                val body = when (req.url.encodedPath) {
                    "/api/super" -> {
                        superCalls.incrementAndGet()
                        restEntered.countDown()
                        releaseRest.await(5, TimeUnit.SECONDS)
                        // Stale REST payload captured before SSE dismissed e101.
                        superPayload(listOf("e101"))
                    }
                    "/api/state" -> JSONObject().put("ok", true)
                    else -> JSONObject()
                }
                ok.body(body.toString().toResponseBody("application/json".toMediaType())).build()
            }.build(),
        )

        val rt = CompanionRuntime(app, api).also { runtime = it }
        withTimeout(10_000) { rt.awaitReady() }
        val session = PairedSession(HubCredentials("https://hub.example", "device", "token"))
        rt.paired.value = session
        rt.applyDecisions(session, rt.nextVersion(session), superPayload(listOf("e101")), DecisionSource.STREAM)
        assertEquals(listOf("e101"), rt.state.value.dashboard.pending.map { it.id })

        // 1. Start first REST decision refresh and hold it in flight (will return stale [e101]).
        val first = async(Dispatchers.IO) { rt.refreshDecisions(session, DecisionSource.RESYNC) }
        assertTrue(restEntered.await(5, TimeUnit.SECONDS))

        // 2. Newer SSE snapshot clears pending to [].
        rt.applyDecisions(session, rt.nextVersion(session), superPayload(emptyList()), DecisionSource.STREAM)
        assertEquals(emptyList<String>(), rt.state.value.dashboard.pending.map { it.id })

        // 3. A second decision check AND full refresh() join the same in-flight REST read AFTER SSE cleared [].
        val second = async(Dispatchers.IO) { rt.refreshDecisions(session, DecisionSource.CHECK) }
        val fullCore = async(Dispatchers.IO) { rt.applyCore(session) }
        delay(80)
        assertEquals("all callers share the single in-flight /api/super call", 1, superCalls.get())

        // 4. Release stale REST [e101]: every waiter applies the original pre-SSE version -> dropped, [] preserved!
        releaseRest.countDown()
        first.await()
        second.await()
        fullCore.await()
        assertEquals(1, superCalls.get())
        assertEquals(
            "stale shared REST response must not resurrect SSE-cleared pending decision",
            emptyList<String>(),
            rt.state.value.dashboard.pending.map { it.id },
        )
        assertTrue("STATE in applyCore still applies cleanly with its own version", rt.state.value.dashboard.stateAvailable)
    }

    @Test
    fun newSessionConcurrentJoinBeforeLazyStartReusesSingleEntry() = runBlocking {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
        try {
            val shared = SharedSuperRead(scope)
            val oldSession = PairedSession(HubCredentials("https://hub.example", "old", "tok1"))
            val newSession = PairedSession(HubCredentials("https://hub.example", "new", "tok2"))

            val oldEntered = CompletableDeferred<Unit>()
            val oldGate = CompletableDeferred<Unit>()
            val newReads = AtomicInteger()
            val newGate = CompletableDeferred<Unit>()
            val secondJoined = CompletableDeferred<Unit>()

            // Start an active read on oldSession whose cancellation callback synchronously triggers
            // a second caller on newSession right before the first newSession caller calls start().
            val oldJob = async {
                shared.await(oldSession) {
                    oldEntered.complete(Unit)
                    try {
                        oldGate.await()
                    } finally {
                        // Fires inside stale.cancel(), after newSession entry is published but before start()!
                        secondJoined.complete(Unit)
                    }
                    VersionedSuper(1L, JSONObject())
                }
            }
            oldEntered.await()

            val firstNew = async {
                shared.await(newSession) {
                    newReads.incrementAndGet()
                    newGate.await()
                    VersionedSuper(2L, JSONObject().put("pending", JSONArray()))
                }
            }
            secondJoined.await()
            val secondNew = async {
                shared.await(newSession) {
                    newReads.incrementAndGet()
                    VersionedSuper(3L, JSONObject().put("pending", JSONArray()))
                }
            }
            delay(80)
            newGate.complete(Unit)

            val r1 = firstNew.await()
            val r2 = secondNew.await()
            assertEquals("concurrent new-session callers must share one read", 1, newReads.get())
            assertEquals(r1.version, r2.version)
            runCatching { oldJob.await() }
            Unit
        } finally {
            scope.cancel()
        }
    }
}
