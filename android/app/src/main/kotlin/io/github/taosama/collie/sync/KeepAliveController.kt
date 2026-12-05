package io.github.taosama.collie.sync

import android.content.Context
import android.content.Intent
import android.util.Log
import androidx.core.content.ContextCompat

/**
 * Starts or stops [SyncKeepAliveService] for the current pairing and keep-alive preference.
 * The call is idempotent while the service is running. A background start rejection (ROM
 * background-start limits) is logged and contained at this boundary: the periodic sync worker
 * remains the fallback until the app is next opened.
 */
internal class KeepAliveController(private val context: Context) {
    fun sync(keepAliveEnabled: Boolean, paired: Boolean) {
        val intent = Intent(context, SyncKeepAliveService::class.java)
        try {
            if (keepAliveEnabled && paired) {
                ContextCompat.startForegroundService(context, intent)
            } else {
                context.stopService(intent)
            }
        } catch (error: RuntimeException) {
            Log.w(TAG, "Could not update the keep-alive service", error)
        }
    }

    private companion object {
        const val TAG = "CollieSync"
    }
}
