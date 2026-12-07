package io.github.taosama.collie.update

import android.content.Intent
import io.github.taosama.collie.diagnostics.PhoneRom
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File
import java.io.IOException

@OptIn(ExperimentalCoroutinesApi::class)
class AppUpdateControllerTest {
    @get:Rule
    val tempFolder = TemporaryFolder()

    private val officialSigner = "260047bb935690cba0eb27713f4840acd818c332eec76d3efeff3839e1fee2b1"
    private val apkPayload = "official-v0.1.3-apk-content"
    private val apkSha256 = sha256Hex(apkPayload.encodeToByteArray())

    private fun releaseJson(
        tag: String = "android-v0.1.3",
        includeApk: Boolean = true,
        includeSums: Boolean = true,
    ): String {
        val assets = buildList {
            if (includeApk) {
                add(
                    """{"name":"collie-android.apk","size":${apkPayload.length},"browser_download_url":"https://github.com/TaoSama/collie/releases/download/$tag/collie-android.apk"}""",
                )
            }
            if (includeSums) {
                add(
                    """{"name":"SHA256SUMS","size":128,"browser_download_url":"https://github.com/TaoSama/collie/releases/download/$tag/SHA256SUMS"}""",
                )
            }
        }.joinToString(",")
        return """[{"tag_name":"$tag","draft":false,"prerelease":false,"html_url":"https://github.com/TaoSama/collie/releases/tag/$tag","body":"- Update notes","assets":[$assets]}]"""
    }

    private class FakeClient(
        var releasesJson: () -> String,
        var checksumText: () -> String,
        var downloadAction: (File, (Long, Long) -> Unit) -> Unit,
    ) : ReleaseDownloadClient {
        var downloadCalls = 0
        override suspend fun fetchOfficialReleasesJson(): String = releasesJson()
        override suspend fun fetchChecksumText(url: String): String = checksumText()
        override suspend fun downloadApk(
            url: String,
            destination: File,
            expectedSizeBytes: Long,
            onProgress: (Long, Long) -> Unit,
        ) {
            downloadCalls++
            destination.parentFile?.mkdirs()
            downloadAction(destination, onProgress)
        }
    }

    private class FakeInstaller(var granted: Boolean = false) : ApkInstallerBridge {
        var commitCount = 0
        var failCommit = false
        override fun canRequestPackageInstalls(): Boolean = granted
        override fun unknownSourcesSettingsIntent(): Intent = Intent("test.UNKNOWN_SOURCES")
        override suspend fun commitInstall(apkFile: File): Int {
            commitCount++
            if (failCommit) throw IOException("commit failed")
            return commitCount
        }
    }

    private fun inspectorOf(
        packageName: String = OFFICIAL_PACKAGE_NAME,
        versionName: String = "0.1.3",
        versionCode: Long = 4L,
        signer: String = officialSigner,
    ) = object : ApkInspector {
        override fun inspectArchive(apkFile: File): InspectedApk =
            InspectedApk(packageName, versionName, versionCode, setOf(signer), setOf(signer))

        override fun installedSigners(packageName: String): Set<String> = setOf(officialSigner)
    }

    @Test
    fun startsUncheckedAndReportsUpToDateOnlyAfterCheck() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val installed = InstalledAppVersion("0.1.2", 3L, OFFICIAL_PACKAGE_NAME, BuildChannel.OFFICIAL)
        val client = FakeClient(
            releasesJson = { releaseJson(tag = "android-v0.1.2") },
            checksumText = { "$apkSha256  collie-android.apk" },
            downloadAction = { _, _ -> },
        )
        val controller = AppUpdateController(
            readInstalledVersion = { installed },
            readRom = { PhoneRom.HYPER_OS },
            client = client,
            inspector = inspectorOf(),
            installer = FakeInstaller(true),
            cacheDirectory = tempFolder.newFolder("cache1"),
            dispatcher = dispatcher,
        )

        assertEquals(AppUpdateState.Unchecked, controller.state.value)
        controller.checkForUpdates()
        assertEquals(AppUpdateState.Checking, controller.state.value)
        advanceUntilIdle()
        assertEquals(AppUpdateState.UpToDate("0.1.2"), controller.state.value)
    }

    @Test
    fun customBuildSkipsOfficialUpdateChecksAndDownloads() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val customInstalled = InstalledAppVersion(
            versionName = "0.1.2",
            versionCode = 3L,
            packageName = "com.example.custom",
            channel = detectBuildChannel("com.example.custom", isCustomBuild = true),
        )
        assertEquals(BuildChannel.CUSTOM, customInstalled.channel)
        assertFalse(customInstalled.canCheckOfficialUpdates)
        assertFalse(customInstalled.canInPlaceUpgradeOfficial)

        var checkCalls = 0
        val client = FakeClient(
            releasesJson = {
                checkCalls++
                releaseJson(tag = "android-v0.1.3", includeApk = true, includeSums = true)
            },
            checksumText = { "$apkSha256  collie-android.apk" },
            downloadAction = { _, _ -> },
        )
        val installer = FakeInstaller(granted = true)
        val controller = AppUpdateController(
            readInstalledVersion = { customInstalled },
            readRom = { PhoneRom.ORIGIN_OS },
            client = client,
            inspector = inspectorOf(),
            installer = installer,
            cacheDirectory = tempFolder.newFolder("cache-custom"),
            dispatcher = dispatcher,
        )

        controller.checkForUpdates()
        advanceUntilIdle()
        assertEquals(AppUpdateState.Unchecked, controller.state.value)
        assertEquals(0, checkCalls)

        val release = selectHighestOfficialRelease(releaseJson(tag = "android-v0.1.3"), PhoneRom.ORIGIN_OS)!!
        controller.startDownloadAndInstall(release)
        advanceUntilIdle()
        assertEquals(0, client.downloadCalls)
        assertEquals(0, installer.commitCount)
        assertEquals(AppUpdateState.Unchecked, controller.state.value)
    }

    @Test
    fun handlesPermissionRecheckCancelInstallAndNeverRevertsInstalledVersionOnRecheck() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        var liveInstalled = InstalledAppVersion("0.1.2", 3L, OFFICIAL_PACKAGE_NAME, BuildChannel.OFFICIAL)
        val client = FakeClient(
            releasesJson = { releaseJson(tag = "android-v0.1.3") },
            checksumText = { "$apkSha256  collie-android.apk" },
            downloadAction = { dest, onProgress ->
                dest.writeText(apkPayload)
                onProgress(apkPayload.length.toLong(), apkPayload.length.toLong())
            },
        )
        val installer = FakeInstaller(granted = false)
        val controller = AppUpdateController(
            readInstalledVersion = { liveInstalled },
            readRom = { PhoneRom.HYPER_OS },
            client = client,
            inspector = inspectorOf(versionCode = 4L),
            installer = installer,
            cacheDirectory = tempFolder.newFolder("cache-flow"),
            dispatcher = dispatcher,
        )

        controller.checkForUpdates()
        advanceUntilIdle()
        val available = controller.state.value as AppUpdateState.Available

        controller.startDownloadAndInstall(available.release)
        advanceUntilIdle()
        val needPerm = controller.state.value as AppUpdateState.PermissionNeeded
        assertFalse(needPerm.recheckFailed)

        // User opens system settings, returns WITHOUT enabling permission -> stays PermissionNeeded with recheckFailed=true
        controller.unknownSourcesIntent()
        controller.onHostResumed()
        advanceUntilIdle()
        val recheckFailed = controller.state.value as AppUpdateState.PermissionNeeded
        assertTrue(recheckFailed.recheckFailed)
        assertEquals(0, installer.commitCount)

        // User opens system settings, enables permission, returns -> auto commits install!
        controller.unknownSourcesIntent()
        installer.granted = true
        controller.onHostResumed()
        advanceUntilIdle()
        assertTrue(controller.state.value is AppUpdateState.WaitingSystemConfirm)
        assertEquals(1, installer.commitCount)

        // User cancels in system confirm -> Failed(INSTALL_CANCELLED) with cached verified APK
        controller.onInstallCancelled()
        val cancelled = controller.state.value as AppUpdateState.Failed
        assertEquals(UpdateFailureKind.INSTALL_CANCELLED, cancelled.kind)
        assertTrue(cancelled.verifiedApkPath != null)

        // User taps Continue Install -> commits again
        controller.retrySystemInstall()
        advanceUntilIdle()
        assertTrue(controller.state.value is AppUpdateState.WaitingSystemConfirm)
        assertEquals(2, installer.commitCount)

        // Install completes -> PackageManager now reports 0.1.3 (4)
        liveInstalled = InstalledAppVersion("0.1.3", 4L, OFFICIAL_PACKAGE_NAME, BuildChannel.OFFICIAL)
        controller.onInstallSucceeded()
        assertEquals(AppUpdateState.Installed("0.1.3", 4L), controller.state.value)
        assertEquals("0.1.3", controller.installed.value.versionName)
        assertEquals(4L, controller.installed.value.versionCode)

        // Re-checking after install keeps 0.1.3 (4) and reports UpToDate("0.1.3"), never reverts to 0.1.2!
        controller.checkForUpdates()
        advanceUntilIdle()
        assertEquals(AppUpdateState.UpToDate("0.1.3"), controller.state.value)
        assertEquals("0.1.3", controller.installed.value.versionName)
        assertEquals(4L, controller.installed.value.versionCode)
    }

    @Test
    fun separatesCheckDownloadVerifyAndSystemRejectedFailures() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val installed = InstalledAppVersion("0.1.2", 3L, OFFICIAL_PACKAGE_NAME, BuildChannel.OFFICIAL)

        // 1. Check failure
        val checkFailController = AppUpdateController(
            readInstalledVersion = { installed },
            readRom = { PhoneRom.HYPER_OS },
            client = FakeClient(
                releasesJson = { throw IOException("timeout") },
                checksumText = { "" },
                downloadAction = { _, _ -> },
            ),
            inspector = inspectorOf(),
            installer = FakeInstaller(true),
            cacheDirectory = tempFolder.newFolder("cache-f1"),
            dispatcher = dispatcher,
        )
        checkFailController.checkForUpdates()
        advanceUntilIdle()
        assertEquals(UpdateFailureKind.CHECK_FAILED, (checkFailController.state.value as AppUpdateState.Failed).kind)

        // 2. Missing APK asset -> VERIFY_FAILED before download
        val missingApkController = AppUpdateController(
            readInstalledVersion = { installed },
            readRom = { PhoneRom.HYPER_OS },
            client = FakeClient(
                releasesJson = { releaseJson(includeApk = false) },
                checksumText = { "" },
                downloadAction = { _, _ -> },
            ),
            inspector = inspectorOf(),
            installer = FakeInstaller(true),
            cacheDirectory = tempFolder.newFolder("cache-f2"),
            dispatcher = dispatcher,
        )
        missingApkController.checkForUpdates()
        advanceUntilIdle()
        val missingApkState = missingApkController.state.value as AppUpdateState.Failed
        assertEquals(UpdateFailureKind.VERIFY_FAILED, missingApkState.kind)
        assertEquals(VerifyFailureReason.MISSING_APK_ASSET, missingApkState.verifyReason)

        // 3. Download network failure -> DOWNLOAD_FAILED
        val dlFailController = AppUpdateController(
            readInstalledVersion = { installed },
            readRom = { PhoneRom.HYPER_OS },
            client = FakeClient(
                releasesJson = { releaseJson() },
                checksumText = { "$apkSha256  collie-android.apk" },
                downloadAction = { _, _ -> throw IOException("connection reset") },
            ),
            inspector = inspectorOf(),
            installer = FakeInstaller(true),
            cacheDirectory = tempFolder.newFolder("cache-f3"),
            dispatcher = dispatcher,
        )
        dlFailController.checkForUpdates()
        advanceUntilIdle()
        dlFailController.startDownloadAndInstall((dlFailController.state.value as AppUpdateState.Available).release)
        advanceUntilIdle()
        assertEquals(UpdateFailureKind.DOWNLOAD_FAILED, (dlFailController.state.value as AppUpdateState.Failed).kind)

        // 4. Version code not newer -> VERIFY_FAILED
        val versionFailController = AppUpdateController(
            readInstalledVersion = { installed },
            readRom = { PhoneRom.HYPER_OS },
            client = FakeClient(
                releasesJson = { releaseJson() },
                checksumText = { "$apkSha256  collie-android.apk" },
                downloadAction = { dest, _ -> dest.writeText(apkPayload) },
            ),
            inspector = inspectorOf(versionCode = 3L),
            installer = FakeInstaller(true),
            cacheDirectory = tempFolder.newFolder("cache-f4"),
            dispatcher = dispatcher,
        )
        versionFailController.checkForUpdates()
        advanceUntilIdle()
        versionFailController.startDownloadAndInstall((versionFailController.state.value as AppUpdateState.Available).release)
        advanceUntilIdle()
        val verFailed = versionFailController.state.value as AppUpdateState.Failed
        assertEquals(UpdateFailureKind.VERIFY_FAILED, verFailed.kind)
        assertEquals(VerifyFailureReason.VERSION_NOT_NEWER, verFailed.verifyReason)

        // 5. System rejected install -> INSTALL_REJECTED
        val rejectController = AppUpdateController(
            readInstalledVersion = { installed },
            readRom = { PhoneRom.HYPER_OS },
            client = FakeClient(
                releasesJson = { releaseJson() },
                checksumText = { "$apkSha256  collie-android.apk" },
                downloadAction = { dest, _ -> dest.writeText(apkPayload) },
            ),
            inspector = inspectorOf(versionCode = 4L),
            installer = FakeInstaller(true),
            cacheDirectory = tempFolder.newFolder("cache-f5"),
            dispatcher = dispatcher,
        )
        rejectController.checkForUpdates()
        advanceUntilIdle()
        rejectController.startDownloadAndInstall((rejectController.state.value as AppUpdateState.Available).release)
        advanceUntilIdle()
        rejectController.onInstallRejected()
        assertEquals(UpdateFailureKind.INSTALL_REJECTED, (rejectController.state.value as AppUpdateState.Failed).kind)
    }
}
