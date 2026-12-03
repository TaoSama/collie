package io.github.taosama.collie.sync

import android.content.Context
import androidx.work.BackoffPolicy
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import androidx.work.workDataOf
import io.github.taosama.collie.CollieApplication
import java.util.concurrent.TimeUnit

private const val SCOPE = "paired-scope"

internal class SyncWork(context: Context) {
    private val manager = WorkManager.getInstance(context)
    private val networkRequired = Constraints.Builder()
        .setRequiredNetworkType(NetworkType.CONNECTED).build()

    fun queue(scope: String) {
        val work = OneTimeWorkRequestBuilder<HubSyncWorker>()
            .setConstraints(networkRequired)
            .setInputData(workDataOf(SCOPE to scope))
            .setBackoffCriteria(BackoffPolicy.EXPONENTIAL, 30, TimeUnit.SECONDS)
            .build()
        manager.enqueueUniqueWork("collie-now-$scope", ExistingWorkPolicy.KEEP, work)
    }

    fun periodic(scope: String, active: Boolean) {
        val minutes = if (active) 15L else 60L
        val work = PeriodicWorkRequestBuilder<HubSyncWorker>(minutes, TimeUnit.MINUTES)
            .setInitialDelay(minutes, TimeUnit.MINUTES)
            .setConstraints(networkRequired)
            .setInputData(workDataOf(SCOPE to scope))
            .setBackoffCriteria(BackoffPolicy.EXPONENTIAL, 30, TimeUnit.SECONDS)
            .build()
        manager.enqueueUniquePeriodicWork("collie-periodic-$scope", ExistingPeriodicWorkPolicy.UPDATE, work)
    }

    fun cancel(scope: String) {
        manager.cancelUniqueWork("collie-now-$scope")
        manager.cancelUniqueWork("collie-periodic-$scope")
    }

    fun cancelSyncWork() {
        // WorkManager tags requests with their worker class name, including existing requests.
        manager.cancelAllWorkByTag(HubSyncWorker::class.java.name)
    }
}

class HubSyncWorker(context: Context, parameters: WorkerParameters) : CoroutineWorker(context, parameters) {
    override suspend fun doWork(): Result {
        val scope = inputData.getString(SCOPE) ?: return Result.failure()
        val runtime = (applicationContext as CollieApplication).runtime
        val synced = runtime.refresh(scope)
        runtime.renderSurfaces()
        return if (synced) Result.success() else Result.retry()
    }
}
