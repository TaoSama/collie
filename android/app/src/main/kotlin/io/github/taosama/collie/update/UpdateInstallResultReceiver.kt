package io.github.taosama.collie.update

import android.content.ActivityNotFoundException
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.util.Log
import io.github.taosama.collie.CollieApplication

private const val UPDATE_TAG = "CollieUpdate"

class UpdateInstallResultReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != ACTION_UPDATE_INSTALL_RESULT) return
        val app = context.applicationContext as? CollieApplication ?: return
        val controller = app.updates
        val status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)
        when (status) {
            PackageInstaller.STATUS_PENDING_USER_ACTION -> {
                val confirm = intent.getParcelableExtra(Intent.EXTRA_INTENT, Intent::class.java)
                if (confirm == null) {
                    Log.w(UPDATE_TAG, "System install confirmation intent was missing")
                    controller.onInstallRejected()
                    return
                }
                confirm.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                try {
                    context.startActivity(confirm)
                } catch (error: ActivityNotFoundException) {
                    Log.w(UPDATE_TAG, "System install confirmation unavailable", error)
                    controller.onInstallRejected()
                } catch (error: SecurityException) {
                    Log.w(UPDATE_TAG, "System install confirmation inaccessible", error)
                    controller.onInstallRejected()
                }
            }
            PackageInstaller.STATUS_SUCCESS -> controller.onInstallSucceeded()
            PackageInstaller.STATUS_FAILURE_ABORTED -> controller.onInstallCancelled()
            else -> {
                val message = intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE)
                Log.w(UPDATE_TAG, "PackageInstaller failed with status=$status message=$message")
                controller.onInstallRejected()
            }
        }
    }
}
