package io.github.taosama.collie.notification

import android.app.NotificationManager

internal fun notificationChannelEnabled(manager: NotificationManager, channelId: String): Boolean =
    notificationChannelVisibility(manager, channelId) == true

internal fun notificationChannelVisibility(manager: NotificationManager, channelId: String): Boolean? {
    val channel = manager.getNotificationChannel(channelId) ?: return null
    val groupBlocked = channel.group?.let { manager.getNotificationChannelGroup(it)?.isBlocked } == true
    return channelVisible(channel.importance, groupBlocked)
}

internal fun channelVisible(importance: Int?, groupBlocked: Boolean): Boolean =
    importance != null && importance > NotificationManager.IMPORTANCE_NONE && !groupBlocked
