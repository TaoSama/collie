package io.github.taosama.collie.notification.vivo

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Context
import android.content.pm.PackageManager
import android.graphics.drawable.Icon
import android.util.Log
import io.github.taosama.collie.R
import io.github.taosama.collie.notification.noticeDigest
import io.github.taosama.collie.sync.DecisionResult
import io.github.taosama.collie.ui.Routes

internal const val DECISION_FEEDBACK_CHANNEL = "collie_decision_feedback"
private const val FEEDBACK_PREFIX = "collie-decision-feedback/"
private const val FEEDBACK_ID = 3

/**
 * Native feedback for SuperX option taps whose result is not confirmed (`操作未确认`) or whose
 * decision was already closed (`这条确认已处理`). Tapping it opens the original decision.
 *
 * Lifecycle per scope and decision: each tap takes a rising attempt number before it waits. Only
 * an attempt newer than the last shown one may replace the notice, and a success from any path
 * ([settle]) withdraws it and covers every attempt taken so far, so a slower earlier result can
 * never bring back or overwrite a newer outcome.
 * The channel, tag and id are separate from reminders, so neither `remindersEnabled` nor the
 * render diff of `LiveNotifications` touches it.
 */
internal class SuperXDecisionFeedback(context: Context) {
    private val app = context.applicationContext
    private val manager by lazy { requireNotNull(app.getSystemService(NotificationManager::class.java)) }
    private var lastAttempt = 0L
    private val lastAttempts = mutableMapOf<String, Long>()

    @Synchronized
    fun begin(): Long = ++lastAttempt

    /** A submission for [id] succeeded in [scope]; earlier failures may no longer show. */
    @Synchronized
    fun settle(scope: String, id: String) {
        val key = key(scope, id)
        lastAttempts[key] = lastAttempt
        manager.cancel(FEEDBACK_PREFIX + key, FEEDBACK_ID)
    }

    /** [result] is null when the receiver stopped waiting or the submission failed. */
    @Synchronized
    fun report(scope: String, id: String, attempt: Long, result: DecisionResult?, currentScope: String?) {
        val title = when (result) {
            null, DecisionResult.UNVERIFIED, DecisionResult.STILL_OPEN, DecisionResult.CHANGED ->
                R.string.decision_feedback_unconfirmed
            DecisionResult.ALREADY_CLOSED -> R.string.decision_already_closed
            else -> return
        }
        val key = key(scope, id)
        val route = Routes.decision(id)
        if (scope != currentScope || route == null || attempt <= (lastAttempts[key] ?: 0L)) return
        if (app.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) return
        ensureChannel()
        val body = app.getString(R.string.decision_feedback_review)
        val notification = Notification.Builder(app, DECISION_FEEDBACK_CHANNEL)
            .setSmallIcon(R.drawable.ic_collie_notification)
            .setLargeIcon(Icon.createWithResource(app, R.mipmap.ic_collie))
            .setContentTitle(app.getString(title))
            .setContentText(body)
            .setStyle(Notification.BigTextStyle().bigText(body))
            .setContentIntent(Routes.pendingIntent(app, route, scope))
            .setAutoCancel(true)
            .setVisibility(Notification.VISIBILITY_PUBLIC)
            .setCategory(Notification.CATEGORY_STATUS)
            .setLocalOnly(true)
            .build()
        try {
            manager.notify(FEEDBACK_PREFIX + key, FEEDBACK_ID, notification)
            lastAttempts[key] = attempt
        } catch (error: SecurityException) {
            Log.w(VivoSuperX.LOG_TAG, "Decision feedback rejected by permission", error)
        }
    }

    /** Unpair or notification loss: withdraw every feedback notice. */
    @Synchronized
    fun clear() {
        lastAttempts.clear()
        manager.activeNotifications
            .filter { it.id == FEEDBACK_ID && it.tag?.startsWith(FEEDBACK_PREFIX) == true }
            .forEach { manager.cancel(it.tag, FEEDBACK_ID) }
    }

    private fun key(scope: String, id: String) = noticeDigest("$scope:$id")

    private fun ensureChannel() {
        val name = app.getString(R.string.notification_feedback_channel)
        val channel = manager.getNotificationChannel(DECISION_FEEDBACK_CHANNEL)
            ?: NotificationChannel(DECISION_FEEDBACK_CHANNEL, name, NotificationManager.IMPORTANCE_HIGH)
        channel.name = name
        channel.description = app.getString(R.string.notification_feedback_description)
        manager.createNotificationChannel(channel)
    }
}
