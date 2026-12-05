package io.github.taosama.collie.sync

import android.app.Service
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.IBinder
import android.util.Log
import io.github.taosama.collie.CollieApplication
import io.github.taosama.collie.notification.KeepAliveNotificationViews

/**
 * Special-use foreground service that owns the ongoing four-counter status notification.
 *
 * Keeping the process in the foreground state lets [ForegroundSync] maintain the paired Hub SSE
 * connection while the app is backgrounded, so cross-device decisions reach the counters within
 * seconds instead of waiting for the periodic WorkManager tick. The notification itself is
 * rendered and updated by `LiveNotifications`; this service only anchors the foreground lifecycle
 * and posts the current bar on (re)start.
 */
class SyncKeepAliveService : Service() {

    override fun onCreate() {
        super.onCreate()
        KeepAliveNotificationViews.ensureChannel(this)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val runtime = (application as? CollieApplication)?.runtime ?: run {
            stopSelf()
            return START_NOT_STICKY
        }
        return try {
            val notification = runtime.notifications.keepAliveNotification()
            startForeground(
                KeepAliveNotificationViews.NOTIFICATION_ID,
                notification,
                ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE,
            )
            if (!runtime.shouldKeepAliveRunning()) {
                stopForeground(STOP_FOREGROUND_REMOVE)
                runtime.onKeepAliveForegroundChanged(false)
                stopSelf()
                return START_NOT_STICKY
            }
            runtime.onKeepAliveForegroundChanged(true)
            Log.i(TAG, "Keep-alive foreground service started")
            START_STICKY
        } catch (error: RuntimeException) {
            // Background-start restrictions or a rejected foreground type must not crash the
            // process; report stopped so SSE and id=2 fall back to WorkManager until foregrounded.
            runtime.onKeepAliveForegroundChanged(false)
            Log.w(TAG, "Could not start the keep-alive foreground service", error)
            stopSelf()
            START_NOT_STICKY
        }
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onDestroy() {
        (application as? CollieApplication)?.runtime?.onKeepAliveForegroundChanged(false)
        Log.i(TAG, "Keep-alive foreground service destroyed")
        super.onDestroy()
    }

    private companion object {
        const val TAG = "CollieKeepAlive"
    }
}
