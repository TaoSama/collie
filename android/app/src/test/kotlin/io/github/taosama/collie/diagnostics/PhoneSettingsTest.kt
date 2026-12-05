package io.github.taosama.collie.diagnostics

import android.app.Application
import android.content.ActivityNotFoundException
import android.content.ContextWrapper
import android.content.Intent
import android.provider.Settings
import io.github.taosama.collie.notification.KEEPALIVE_CHANNEL
import io.github.taosama.collie.notification.REMINDER_CHANNEL
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], manifest = Config.NONE, application = Application::class)
class PhoneSettingsTest {
    @Test
    fun channelsOpenTheCorrectSystemSettingsScreen() {
        val context = SettingsContext()
        val channels = mapOf(
            PhoneSettingsPage.KEEPALIVE_CHANNEL to KEEPALIVE_CHANNEL,
            PhoneSettingsPage.REMINDER_CHANNEL to REMINDER_CHANNEL,
        )
        channels.forEach { (page, channel) ->
            assertTrue(openPhoneSettings(context, page, PhoneRom.ANDROID))
            val intent = context.starts.last()
            assertEquals(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS, intent.action)
            assertEquals(context.packageName, intent.getStringExtra(Settings.EXTRA_APP_PACKAGE))
            assertEquals(channel, intent.getStringExtra(Settings.EXTRA_CHANNEL_ID))
        }
    }

    @Test
    fun appNotificationSettingsIncludesPackage() {
        val context = SettingsContext()
        assertTrue(openPhoneSettings(context, PhoneSettingsPage.NOTIFICATIONS, PhoneRom.ANDROID))
        val intent = context.starts.single()
        assertEquals(Settings.ACTION_APP_NOTIFICATION_SETTINGS, intent.action)
        assertEquals(context.packageName, intent.getStringExtra(Settings.EXTRA_APP_PACKAGE))
    }

    @Test
    fun missingBatteryScreenFallsBackToAppDetails() {
        val context = SettingsContext { intent ->
            if (intent.action == Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS) {
                throw ActivityNotFoundException()
            }
        }
        assertTrue(openPhoneSettings(context, PhoneSettingsPage.BATTERY, PhoneRom.ANDROID))
        assertEquals(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS, context.starts.first().action)
        assertEquals(2, context.starts.size)
        assertAppDetails(context)
    }

    @Test
    fun hyperOsAttemptsAutostartBeforeFallingBackOnAccessDenied() {
        val context = SettingsContext { intent ->
            if (intent.component != null) throw SecurityException("Restricted by the system")
        }
        assertTrue(openPhoneSettings(context, PhoneSettingsPage.AUTOSTART, PhoneRom.HYPER_OS))
        val component = requireNotNull(context.starts.first().component)
        assertEquals("com.miui.securitycenter", component.packageName)
        assertEquals("com.miui.permcenter.autostart.AutoStartManagementActivity", component.className)
        assertEquals(2, context.starts.size)
        assertAppDetails(context)
    }

    @Test
    fun otherRomsGoStraightToAppDetailsAndReportIfUnavailable() {
        val context = SettingsContext { throw ActivityNotFoundException() }
        assertFalse(openPhoneSettings(context, PhoneSettingsPage.AUTOSTART, PhoneRom.COLOR_OS))
        assertEquals(1, context.starts.size)
        assertAppDetails(context)
    }

    private fun assertAppDetails(context: SettingsContext) {
        val intent = context.starts.last()
        assertEquals(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, intent.action)
        assertEquals("package:${context.packageName}", intent.dataString)
    }

    private class SettingsContext(private val tryStart: (Intent) -> Unit = {}) :
        ContextWrapper(RuntimeEnvironment.getApplication()) {
        val starts = mutableListOf<Intent>()

        override fun startActivity(intent: Intent) {
            starts += intent
            tryStart(intent)
        }
    }
}
