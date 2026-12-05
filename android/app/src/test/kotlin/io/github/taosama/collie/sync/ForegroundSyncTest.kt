package io.github.taosama.collie.sync

import android.app.Application
import android.content.Context
import android.net.ConnectivityManager
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], application = Application::class)
class ForegroundSyncTest {

    @Test
    fun activeNetworkEqualityTriggersReconnectOnValidationAndUnblockChanges() {
        val cm = RuntimeEnvironment.getApplication().getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager
        val network = requireNotNull(cm.activeNetwork)

        val unvalidated = ActiveNetwork(network, validated = false, blocked = false)
        val validated = ActiveNetwork(network, validated = true, blocked = false)
        val validatedAgain = ActiveNetwork(network, validated = true, blocked = false)
        val blocked = ActiveNetwork(network, validated = true, blocked = true)

        assertNotEquals(
            "NET_CAPABILITY_VALIDATED flip must emit a new state to cancel stale backoff/timeouts",
            unvalidated,
            validated,
        )
        assertEquals(
            "unrelated capability updates while already validated must not trigger reconnect",
            validated,
            validatedAgain,
        )
        assertNotEquals(
            "blocked status change must emit a new state so unblock reconnects immediately",
            validated,
            blocked,
        )
    }
}
