package io.github.taosama.collie.sync

import android.app.Application
import android.app.Notification
import io.github.taosama.collie.data.CompanionStatusCounts
import io.github.taosama.collie.notification.KeepAliveNotificationViews
import kotlinx.coroutines.CompletableDeferred
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], application = Application::class)
class SyncKeepAliveServiceTest {

    private val app get() = RuntimeEnvironment.getApplication()

    private class FakeBinding(
        private val notificationProvider: () -> Notification,
        private val readyDeferred: CompletableDeferred<Unit> = CompletableDeferred(),
        var keepRunning: Boolean = false,
    ) : KeepAliveRuntimeBinding {
        val foregroundEvents = mutableListOf<Boolean>()
        var isForeground = false

        override val isReady: Boolean get() = readyDeferred.isCompleted
        override suspend fun awaitReady() = readyDeferred.await()
        override fun shouldKeepAliveRunning(): Boolean = keepRunning
        override fun keepAliveNotification(): Notification = notificationProvider()
        override fun onKeepAliveForegroundChanged(running: Boolean) {
            isForeground = running
            foregroundEvents += running
        }

        fun completeRestore(shouldKeepRunning: Boolean) {
            keepRunning = shouldKeepRunning
            readyDeferred.complete(Unit)
        }
    }

    private fun buildService(binding: FakeBinding): SyncKeepAliveService {
        val controller = Robolectric.buildService(SyncKeepAliveService::class.java)
        val service = controller.get()
        service.bindingOverride = binding
        controller.create()
        return service
    }

    private fun barNotification(): Notification =
        KeepAliveNotificationViews.build(app, CompanionStatusCounts(0, 0, 1, 0, 1, 1), stale = true)

    @Test
    fun stickyRecreationWaitsForRestoreAndStaysRunningWhenPairedAndEnabled() {
        val binding = FakeBinding(::barNotification)
        val service = buildService(binding)
        val shadow = Shadows.shadowOf(service)

        val mode = service.onStartCommand(null, 0, 1)

        assertEquals(android.app.Service.START_STICKY, mode)
        assertTrue("must promote to foreground before restore finishes", shadow.isLastForegroundNotificationAttached)
        assertTrue(binding.isForeground)
        assertFalse(shadow.isStoppedBySelf)

        binding.completeRestore(shouldKeepRunning = true)
        assertFalse("must stay up once restore confirms paired + enabled", shadow.isStoppedBySelf)
        assertTrue(binding.isForeground)
    }

    @Test
    fun stickyRecreationStopsItselfAfterRestoreConfirmsUnpairedOrDisabled() {
        val binding = FakeBinding(::barNotification)
        val service = buildService(binding)
        val shadow = Shadows.shadowOf(service)

        val mode = service.onStartCommand(null, 0, 1)
        assertEquals(android.app.Service.START_STICKY, mode)
        assertTrue(binding.isForeground)
        assertFalse(shadow.isStoppedBySelf)

        binding.completeRestore(shouldKeepRunning = false)
        assertTrue("must stop itself once restore sees unpaired/disabled", shadow.isStoppedBySelf)
        assertFalse(binding.isForeground)
    }

    @Test
    fun readyRuntimeWithDisabledKeepAliveStopsImmediately() {
        val ready = CompletableDeferred(Unit)
        val binding = FakeBinding(::barNotification, readyDeferred = ready, keepRunning = false)
        val service = buildService(binding)
        val shadow = Shadows.shadowOf(service)

        val mode = service.onStartCommand(null, 0, 1)

        assertEquals(android.app.Service.START_NOT_STICKY, mode)
        assertTrue(shadow.isStoppedBySelf)
        assertFalse(binding.isForeground)
    }

    @Test
    fun stickyRecreationStopsItselfWhenRestoreTimesOut() {
        val binding = FakeBinding(::barNotification)
        val controller = Robolectric.buildService(SyncKeepAliveService::class.java)
        val service = controller.get()
        service.bindingOverride = binding
        service.restoreTimeoutMillis = 50L
        controller.create()
        val shadow = Shadows.shadowOf(service)

        val mode = service.onStartCommand(null, 0, 1)
        assertEquals(android.app.Service.START_STICKY, mode)
        assertTrue(binding.isForeground)

        // Advance Robolectric main looper past the bounded wait without completing restore.
        val deadline = System.currentTimeMillis() + 500L
        while (!shadow.isStoppedBySelf && System.currentTimeMillis() < deadline) {
            Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(20))
            Thread.sleep(20)
        }
        assertTrue("service must exit when restore hangs past timeout", shadow.isStoppedBySelf)
        assertFalse(binding.isForeground)
    }

    @Test
    fun destroyingServiceWhileWaitingForRestoreCancelsWaitAndClearsForeground() {
        val binding = FakeBinding(::barNotification)
        val controller = Robolectric.buildService(SyncKeepAliveService::class.java)
        val service = controller.get()
        service.bindingOverride = binding
        controller.create()

        service.onStartCommand(null, 0, 1)
        assertTrue(binding.isForeground)

        controller.destroy()
        assertFalse(binding.isForeground)

        val eventsAtDestroy = binding.foregroundEvents.size
        binding.completeRestore(shouldKeepRunning = false)
        assertEquals(eventsAtDestroy, binding.foregroundEvents.size)
    }
}
