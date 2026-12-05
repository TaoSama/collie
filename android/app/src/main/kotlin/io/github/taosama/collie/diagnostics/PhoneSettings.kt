package io.github.taosama.collie.diagnostics

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.Settings
import android.util.Log
import io.github.taosama.collie.notification.KEEPALIVE_CHANNEL
import io.github.taosama.collie.notification.REMINDER_CHANNEL

internal enum class PhoneSettingsPage {
    NOTIFICATIONS, KEEPALIVE_CHANNEL, REMINDER_CHANNEL, BATTERY, AUTOSTART, APP_DETAILS,
}

internal fun openPhoneSettings(
    context: Context,
    destination: PhoneSettingsPage,
    rom: PhoneRom,
): Boolean {
    val primary = if (destination == PhoneSettingsPage.AUTOSTART && rom != PhoneRom.HYPER_OS && rom != PhoneRom.MIUI) {
        PhoneSettingsPage.APP_DETAILS
    } else {
        destination
    }
    return launch(context, primary) ||
        (primary != PhoneSettingsPage.APP_DETAILS && launch(context, PhoneSettingsPage.APP_DETAILS))
}

private fun launch(context: Context, page: PhoneSettingsPage): Boolean = try {
    context.startActivity(page.intent(context.packageName))
    true
} catch (error: ActivityNotFoundException) {
    Log.i(DIAGNOSTICS_TAG, "Settings activity unavailable for $page", error)
    false
} catch (error: SecurityException) {
    Log.i(DIAGNOSTICS_TAG, "Settings activity inaccessible for $page", error)
    false
}

private fun PhoneSettingsPage.intent(packageName: String): Intent = when (this) {
    PhoneSettingsPage.NOTIFICATIONS -> Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
        .putExtra(Settings.EXTRA_APP_PACKAGE, packageName)
    PhoneSettingsPage.KEEPALIVE_CHANNEL -> channelIntent(packageName, KEEPALIVE_CHANNEL)
    PhoneSettingsPage.REMINDER_CHANNEL -> channelIntent(packageName, REMINDER_CHANNEL)
    PhoneSettingsPage.BATTERY -> Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)
    PhoneSettingsPage.AUTOSTART -> Intent().setClassName(
        "com.miui.securitycenter",
        "com.miui.permcenter.autostart.AutoStartManagementActivity",
    )
    PhoneSettingsPage.APP_DETAILS -> Intent(
        Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
        Uri.fromParts("package", packageName, null),
    )
}

private fun channelIntent(packageName: String, channel: String): Intent =
    Intent(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS)
        .putExtra(Settings.EXTRA_APP_PACKAGE, packageName)
        .putExtra(Settings.EXTRA_CHANNEL_ID, channel)
