package io.github.taosama.collie.diagnostics

import android.app.ApplicationExitInfo
import android.app.NotificationManager
import io.github.taosama.collie.notification.NotificationPermissionStatus
import io.github.taosama.collie.notification.channelVisible
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class PhoneReadinessTest {
    private val permission = NotificationPermissionStatus(
        notificationsEnabled = true,
        keepAliveChannelVisible = true,
        reminderChannelVisible = true,
    )
    private val healthy = PhoneReadiness(permission, true, false, BackgroundExit.NONE, PhoneRom.ANDROID)

    @Test
    fun eachRestrictionIndependentlyFlagsSelfCheck() {
        assertFalse(healthy.hasIssues(remindersEnabled = true, keepAliveEnabled = true))
        listOf(
            healthy.copy(notifications = permission.copy(notificationsEnabled = false)),
            healthy.copy(notifications = permission.copy(keepAliveChannelVisible = false)),
            healthy.copy(notifications = permission.copy(reminderChannelVisible = false)),
            healthy.copy(batteryUnrestricted = false),
            healthy.copy(backgroundRestricted = true),
            healthy.copy(previousExit = BackgroundExit.FROZEN),
        ).forEach {
            assertTrue(it.hasIssues(remindersEnabled = true, keepAliveEnabled = true))
        }
    }

    @Test
    fun unavailableExitHistoryIsInformational() {
        assertFalse(
            healthy.copy(previousExit = BackgroundExit.UNAVAILABLE)
                .hasIssues(remindersEnabled = true, keepAliveEnabled = true),
        )
    }

    @Test
    fun disabledReminderChannelOnlyWarnsWhenAppRemindersAreEnabled() {
        val report = healthy.copy(notifications = permission.copy(reminderChannelVisible = false))
        assertFalse(report.hasIssues(remindersEnabled = false, keepAliveEnabled = true))
        assertTrue(report.hasIssues(remindersEnabled = true, keepAliveEnabled = true))
        assertTrue(
            report.copy(backgroundRestricted = true)
                .hasIssues(remindersEnabled = false, keepAliveEnabled = true),
        )
    }

    @Test
    fun disabledKeepAliveChannelOnlyWarnsWhenKeepAliveIsEnabled() {
        val report = healthy.copy(notifications = permission.copy(keepAliveChannelVisible = false))
        assertFalse(report.hasIssues(remindersEnabled = true, keepAliveEnabled = false))
        assertTrue(report.hasIssues(remindersEnabled = true, keepAliveEnabled = true))
    }

    @Test
    fun channelMustExistWithPositiveImportanceAndAnUnblockedGroup() {
        assertFalse(channelVisible(null, groupBlocked = false))
        assertFalse(channelVisible(NotificationManager.IMPORTANCE_NONE, groupBlocked = false))
        assertFalse(channelVisible(NotificationManager.IMPORTANCE_DEFAULT, groupBlocked = true))
        assertTrue(channelVisible(NotificationManager.IMPORTANCE_MIN, groupBlocked = false))
    }

    @Test
    fun diagnosticDistinguishesMissingChannelFromDisabledChannel() {
        assertEquals(DiagnosticChannel.MISSING, diagnosticChannel(null, groupBlocked = false))
        assertEquals(DiagnosticChannel.OFF, diagnosticChannel(NotificationManager.IMPORTANCE_NONE, groupBlocked = false))
        assertEquals(DiagnosticChannel.OFF, diagnosticChannel(NotificationManager.IMPORTANCE_HIGH, groupBlocked = true))
        assertEquals(DiagnosticChannel.ON, diagnosticChannel(NotificationManager.IMPORTANCE_MIN, groupBlocked = false))
    }

    @Test
    fun classifiesSystemTerminationAndIgnoresNormalExits() {
        val reasons = mapOf(
            ApplicationExitInfo.REASON_LOW_MEMORY to BackgroundExit.LOW_MEMORY,
            ApplicationExitInfo.REASON_EXCESSIVE_RESOURCE_USAGE to BackgroundExit.RESOURCE_LIMIT,
            ApplicationExitInfo.REASON_FREEZER to BackgroundExit.FROZEN,
            ApplicationExitInfo.REASON_USER_REQUESTED to BackgroundExit.NONE,
            ApplicationExitInfo.REASON_USER_STOPPED to BackgroundExit.NONE,
            ApplicationExitInfo.REASON_EXIT_SELF to BackgroundExit.NONE,
            ApplicationExitInfo.REASON_PACKAGE_UPDATED to BackgroundExit.NONE,
            ApplicationExitInfo.REASON_SIGNALED to BackgroundExit.NONE,
            null to BackgroundExit.NONE,
        )
        reasons.forEach { (reason, expected) -> assertEquals(expected, backgroundExit(reason)) }
        assertEquals(BackgroundExit.KILLED, backgroundExit(ApplicationExitInfo.REASON_SIGNALED, killedBySignal = true))
    }

    @Test
    fun romIdentificationUsesSpecificPropertiesBeforeFallbacks() {
        assertEquals(
            PhoneRom.HYPER_OS,
            identifyRom(mapOf("ro.mi.os.version.name" to "OS3.0", "ro.miui.ui.version.name" to "V816")),
        )
        assertEquals(PhoneRom.MIUI, identifyRom(mapOf("ro.miui.ui.version.name" to "V14")))
        assertEquals(PhoneRom.COLOR_OS, identifyRom(mapOf("ro.build.version.opporom" to "V16")))
        assertEquals(PhoneRom.ORIGIN_OS, identifyRom(mapOf("ro.vivo.os.name" to "originos")))
        assertEquals(PhoneRom.MAGIC_OS, identifyRom(mapOf("ro.build.version.magicos" to "10")))
        assertEquals(PhoneRom.ANDROID, identifyRom(mapOf("ro.vivo.os.name" to "Funtouch OS")))
        assertEquals(PhoneRom.ANDROID, identifyRom(emptyMap()))
    }
}
