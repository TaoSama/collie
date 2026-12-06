package io.github.taosama.collie.notification

import android.app.Application
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], application = Application::class)
class NotificationPreferencesTest {
    private val app get() = RuntimeEnvironment.getApplication()

    @Test
    fun defaultsToLocalRemindersWithoutASavedChoice() {
        assertTrue(NotificationPreferences(app).settings.value.remindersEnabled)
    }

    @Test
    fun keepsExplicitWebAndLocalChoicesWhenPreferencesAreReopened() {
        val preferences = NotificationPreferences(app)
        preferences.setRemindersEnabled(false)
        assertFalse(NotificationPreferences(app).settings.value.remindersEnabled)

        preferences.setRemindersEnabled(true)
        assertTrue(NotificationPreferences(app).settings.value.remindersEnabled)
    }

    @Test
    fun defaultsToLiveRunningEnabledAndPreservesChoiceAcrossLiveMasterToggle() {
        val preferences = NotificationPreferences(app)
        assertTrue(preferences.settings.value.liveEnabled)
        assertTrue(preferences.settings.value.liveRunningEnabled)

        preferences.setLiveRunningEnabled(false)
        assertFalse(NotificationPreferences(app).settings.value.liveRunningEnabled)

        preferences.setLiveEnabled(false)
        assertFalse(NotificationPreferences(app).settings.value.liveEnabled)
        assertFalse(NotificationPreferences(app).settings.value.liveRunningEnabled)

        preferences.setLiveEnabled(true)
        assertTrue(NotificationPreferences(app).settings.value.liveEnabled)
        assertFalse(NotificationPreferences(app).settings.value.liveRunningEnabled)

        preferences.setLiveRunningEnabled(true)
        preferences.setLiveEnabled(false)
        preferences.setLiveEnabled(true)
        assertTrue(NotificationPreferences(app).settings.value.liveRunningEnabled)
    }
}
