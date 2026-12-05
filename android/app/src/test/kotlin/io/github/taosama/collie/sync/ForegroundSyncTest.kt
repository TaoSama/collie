package io.github.taosama.collie.sync

import android.app.Application
import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowNetwork
import org.robolectric.shadows.ShadowNetworkCapabilities

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], application = Application::class)
class ForegroundSyncTest {

    @Test
    fun sequentialReducerPreventsInitialOfflineFromOverwritingAvailableAndIgnoresStaleNetworks() {
        val net1 = ShadowNetwork.newInstance(101)
        val net2 = ShadowNetwork.newInstance(102)

        // InitialOffline arriving before Available keeps offline until Available fires.
        var state = reduceNetworkState(null, NetworkEvent.InitialOffline)
        assertNull(state)
        state = reduceNetworkState(state, NetworkEvent.Available(net1))
        assertEquals(ActiveNetwork(net1, validated = false, blocked = false), state)

        // InitialOffline arriving AFTER Available must never overwrite the active network.
        state = reduceNetworkState(state, NetworkEvent.InitialOffline)
        assertEquals(ActiveNetwork(net1, validated = false, blocked = false), state)

        // Validation and unblock transitions update the active network.
        state = reduceNetworkState(state, NetworkEvent.CapabilitiesChanged(net1, validated = true))
        assertEquals(ActiveNetwork(net1, validated = true, blocked = false), state)
        state = reduceNetworkState(state, NetworkEvent.BlockedChanged(net1, blocked = true))
        assertEquals(ActiveNetwork(net1, validated = true, blocked = true), state)
        state = reduceNetworkState(state, NetworkEvent.BlockedChanged(net1, blocked = false))
        assertEquals(ActiveNetwork(net1, validated = true, blocked = false), state)

        // Switching to net2 ignores late Lost / Capabilities / Blocked events from stale net1.
        state = reduceNetworkState(state, NetworkEvent.Available(net2))
        assertEquals(ActiveNetwork(net2, validated = false, blocked = false), state)
        state = reduceNetworkState(state, NetworkEvent.Lost(net1))
        state = reduceNetworkState(state, NetworkEvent.CapabilitiesChanged(net1, validated = true))
        state = reduceNetworkState(state, NetworkEvent.BlockedChanged(net1, blocked = true))
        assertEquals(ActiveNetwork(net2, validated = false, blocked = false), state)

        // Losing net2 clears state and ignores subsequent net2 capability events.
        state = reduceNetworkState(state, NetworkEvent.Lost(net2))
        assertNull(state)
        state = reduceNetworkState(state, NetworkEvent.CapabilitiesChanged(net2, validated = true))
        assertNull(state)
    }

    @Test
    fun defaultNetworkStreamsCallbacksSequentiallyAndUnregistersOnCancel() = runBlocking {
        val app = RuntimeEnvironment.getApplication()
        val cm = app.getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager
        val shadowCm = Shadows.shadowOf(cm)
        val net1 = ShadowNetwork.newInstance(201)
        val validatedCaps = ShadowNetworkCapabilities.newInstance().also { caps ->
            Shadows.shadowOf(caps).addCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)
        }

        val collected = mutableListOf<ActiveNetwork?>()
        val job = launch(Dispatchers.Unconfined) {
            defaultNetwork(app).toList(collected)
        }

        assertEquals(1, shadowCm.networkCallbacks.size)
        val callback = shadowCm.networkCallbacks.single()
        callback.onAvailable(net1)
        callback.onCapabilitiesChanged(net1, validatedCaps)
        callback.onLost(net1)

        job.cancel()
        job.join()

        assertTrue("callback must unregister on flow cancel", shadowCm.networkCallbacks.isEmpty())
        assertEquals(
            listOf(
                null,
                ActiveNetwork(net1, validated = false, blocked = false),
                ActiveNetwork(net1, validated = true, blocked = false),
                null,
            ),
            collected,
        )
    }
}
