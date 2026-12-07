package io.github.taosama.collie.update

import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.util.Log
import io.github.taosama.collie.R
import io.github.taosama.collie.diagnostics.PhoneRom
import io.github.taosama.collie.diagnostics.deviceRom
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import java.io.File
import java.io.IOException

private const val CONTROLLER_TAG = "CollieUpdate"

internal class AppUpdateController internal constructor(
    private val readInstalledVersion: () -> InstalledAppVersion,
    private val readRom: () -> PhoneRom,
    private val client: ReleaseDownloadClient,
    private val inspector: ApkInspector,
    private val installer: ApkInstallerBridge,
    private val cacheDirectory: File,
    dispatcher: CoroutineDispatcher = Dispatchers.Main.immediate,
) {
    private val scope = CoroutineScope(SupervisorJob() + dispatcher)
    private val _installed = MutableStateFlow(readInstalledVersion())
    val installed: StateFlow<InstalledAppVersion> = _installed.asStateFlow()

    private val _state = MutableStateFlow<AppUpdateState>(AppUpdateState.Unchecked)
    val state: StateFlow<AppUpdateState> = _state.asStateFlow()

    private var activeJob: Job? = null
    private var awaitingPermissionReturn: Boolean = false

    fun refreshInstalledVersion(): InstalledAppVersion {
        val current = readInstalledVersion()
        _installed.value = current
        return current
    }

    fun checkForUpdates() {
        val currentState = _state.value
        if (currentState is AppUpdateState.Checking ||
            currentState is AppUpdateState.Downloading ||
            currentState is AppUpdateState.Verifying ||
            currentState is AppUpdateState.WaitingSystemConfirm
        ) {
            return
        }
        val installedNow = refreshInstalledVersion()
        if (!installedNow.canCheckOfficialUpdates) return
        awaitingPermissionReturn = false
        activeJob?.cancel()
        _state.value = AppUpdateState.Checking
        activeJob = scope.launch {
            try {
                val releasesJson = client.fetchOfficialReleasesJson()
                val latest = selectHighestOfficialRelease(releasesJson, readRom())
                if (latest == null || !isCandidateVersionNewer(installedNow, latest.version)) {
                    _state.value = AppUpdateState.UpToDate(installedNow.versionName)
                    return@launch
                }
                if (installedNow.canInPlaceUpgradeOfficial) {
                    if (latest.apkAsset == null) {
                        _state.value = AppUpdateState.Failed(
                            kind = UpdateFailureKind.VERIFY_FAILED,
                            release = latest,
                            verifyReason = VerifyFailureReason.MISSING_APK_ASSET,
                        )
                        return@launch
                    }
                    if (latest.checksumAsset == null) {
                        _state.value = AppUpdateState.Failed(
                            kind = UpdateFailureKind.VERIFY_FAILED,
                            release = latest,
                            verifyReason = VerifyFailureReason.MISSING_CHECKSUM_ASSET,
                        )
                        return@launch
                    }
                }
                _state.value = AppUpdateState.Available(latest)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: IOException) {
                logInfo("Official release check failed", error)
                _state.value = AppUpdateState.Failed(kind = UpdateFailureKind.CHECK_FAILED)
            } catch (error: IllegalArgumentException) {
                logInfo("Official release check rejected", error)
                _state.value = AppUpdateState.Failed(kind = UpdateFailureKind.CHECK_FAILED)
            }
        }
    }

    fun startDownloadAndInstall(release: OfficialRelease) {
        val installedNow = refreshInstalledVersion()
        // Non-official builds never download or install an official APK in-place.
        if (!installedNow.canInPlaceUpgradeOfficial) return
        val apkAsset = release.apkAsset
        if (apkAsset == null) {
            _state.value = AppUpdateState.Failed(
                kind = UpdateFailureKind.VERIFY_FAILED,
                release = release,
                verifyReason = VerifyFailureReason.MISSING_APK_ASSET,
            )
            return
        }
        val checksumAsset = release.checksumAsset
        if (checksumAsset == null) {
            _state.value = AppUpdateState.Failed(
                kind = UpdateFailureKind.VERIFY_FAILED,
                release = release,
                verifyReason = VerifyFailureReason.MISSING_CHECKSUM_ASSET,
            )
            return
        }
        awaitingPermissionReturn = false
        activeJob?.cancel()
        val destination = File(cacheDirectory, "${release.tag}-${apkAsset.name}")
        _state.value = AppUpdateState.Downloading(release, 0L, apkAsset.sizeBytes)
        activeJob = scope.launch {
            val expectedSha256 = try {
                val checksumText = client.fetchChecksumText(checksumAsset.downloadUrl)
                parseSha256Sums(checksumText, apkAsset.name)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: IOException) {
                logInfo("Failed to download SHA256SUMS", error)
                _state.value = AppUpdateState.Failed(kind = UpdateFailureKind.DOWNLOAD_FAILED, release = release)
                return@launch
            }
            if (expectedSha256 == null) {
                _state.value = AppUpdateState.Failed(
                    kind = UpdateFailureKind.VERIFY_FAILED,
                    release = release,
                    verifyReason = VerifyFailureReason.MISSING_CHECKSUM_ENTRY,
                )
                return@launch
            }
            try {
                client.downloadApk(apkAsset.downloadUrl, destination, apkAsset.sizeBytes) { downloaded, total ->
                    if (_state.value is AppUpdateState.Downloading) {
                        _state.value = AppUpdateState.Downloading(release, downloaded, total)
                    }
                }
            } catch (cancelled: CancellationException) {
                destination.delete()
                throw cancelled
            } catch (error: IOException) {
                logInfo("APK download failed", error)
                destination.delete()
                _state.value = AppUpdateState.Failed(kind = UpdateFailureKind.DOWNLOAD_FAILED, release = release)
                return@launch
            }

            _state.value = AppUpdateState.Verifying(release)
            val verification = verifyDownloadedApk(destination, expectedSha256, installedNow, inspector)
            when (verification) {
                is ApkVerificationResult.Rejected -> {
                    destination.delete()
                    _state.value = AppUpdateState.Failed(
                        kind = UpdateFailureKind.VERIFY_FAILED,
                        release = release,
                        verifyReason = verification.reason,
                    )
                }
                is ApkVerificationResult.Verified -> proceedToInstall(release, destination)
            }
        }
    }

    fun cancelDownload() {
        val current = _state.value
        if (current is AppUpdateState.Downloading) {
            activeJob?.cancel()
            activeJob = null
            _state.value = AppUpdateState.Available(current.release)
        } else if (current is AppUpdateState.PermissionNeeded) {
            awaitingPermissionReturn = false
            File(current.verifiedApkPath).delete()
            _state.value = AppUpdateState.Available(current.release)
        }
    }

    fun unknownSourcesIntent(): Intent {
        awaitingPermissionReturn = true
        return installer.unknownSourcesSettingsIntent()
    }

    fun retrySystemInstall() {
        val current = _state.value
        val (release, apkPath) = when (current) {
            is AppUpdateState.Failed -> {
                if (current.kind != UpdateFailureKind.INSTALL_CANCELLED) return
                val rel = current.release ?: return
                val path = current.verifiedApkPath ?: return
                rel to path
            }
            is AppUpdateState.PermissionNeeded -> current.release to current.verifiedApkPath
            else -> return
        }
        val file = File(apkPath)
        if (!file.isFile) {
            _state.value = AppUpdateState.Available(release)
            return
        }
        activeJob?.cancel()
        activeJob = scope.launch {
            proceedToInstall(release, file)
        }
    }

    fun onHostResumed() {
        val previous = _installed.value
        val currentInstalled = refreshInstalledVersion()
        if (currentInstalled.versionCode > previous.versionCode &&
            (_state.value is AppUpdateState.WaitingSystemConfirm || _state.value is AppUpdateState.PermissionNeeded)
        ) {
            onInstallSucceeded()
            return
        }
        val currentState = _state.value
        if (awaitingPermissionReturn && currentState is AppUpdateState.PermissionNeeded) {
            awaitingPermissionReturn = false
            val file = File(currentState.verifiedApkPath)
            if (!file.isFile) {
                _state.value = AppUpdateState.Available(currentState.release)
                return
            }
            if (installer.canRequestPackageInstalls()) {
                activeJob?.cancel()
                activeJob = scope.launch {
                    proceedToInstall(currentState.release, file)
                }
            } else {
                _state.value = currentState.copy(recheckFailed = true)
            }
        }
    }

    internal fun onInstallSucceeded() {
        awaitingPermissionReturn = false
        clearCachedApks()
        val updated = refreshInstalledVersion()
        _state.value = AppUpdateState.Installed(updated.versionName, updated.versionCode)
    }

    internal fun onInstallCancelled() {
        awaitingPermissionReturn = false
        val current = _state.value
        val (release, apkPath) = when (current) {
            is AppUpdateState.WaitingSystemConfirm -> current.release to current.verifiedApkPath
            else -> null to null
        }
        _state.value = AppUpdateState.Failed(
            kind = UpdateFailureKind.INSTALL_CANCELLED,
            release = release,
            verifiedApkPath = apkPath,
        )
    }

    internal fun onInstallRejected() {
        awaitingPermissionReturn = false
        val release = (_state.value as? AppUpdateState.WaitingSystemConfirm)?.release
        clearCachedApks()
        _state.value = AppUpdateState.Failed(
            kind = UpdateFailureKind.INSTALL_REJECTED,
            release = release,
        )
    }

    private suspend fun proceedToInstall(release: OfficialRelease, verifiedApk: File) {
        if (!installer.canRequestPackageInstalls()) {
            _state.value = AppUpdateState.PermissionNeeded(
                release = release,
                verifiedApkPath = verifiedApk.absolutePath,
                recheckFailed = false,
            )
            return
        }
        _state.value = AppUpdateState.WaitingSystemConfirm(release, verifiedApk.absolutePath)
        try {
            installer.commitInstall(verifiedApk)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Throwable) {
            logWarn("Failed to commit PackageInstaller session", error)
            verifiedApk.delete()
            _state.value = AppUpdateState.Failed(
                kind = UpdateFailureKind.INSTALL_REJECTED,
                release = release,
            )
        }
    }

    private fun clearCachedApks() {
        cacheDirectory.listFiles()?.forEach { file ->
            if (file.isFile) file.delete()
        }
    }

    companion object {
        fun create(context: Context): AppUpdateController = AppUpdateController(
            readInstalledVersion = { readInstalledAppVersion(context) },
            readRom = { deviceRom() },
            client = OfficialReleaseClient(),
            inspector = AndroidApkInspector(context),
            installer = AndroidApkInstallerBridge(context),
            cacheDirectory = File(context.cacheDir, "updates"),
        )
    }
}

internal fun readInstalledAppVersion(context: Context): InstalledAppVersion {
    val packageName = context.packageName
    val info = try {
        context.packageManager.getPackageInfo(packageName, PackageManager.PackageInfoFlags.of(0L))
    } catch (_: PackageManager.NameNotFoundException) {
        null
    }
    val isCustomBuild = runCatching { context.resources.getBoolean(R.bool.collie_custom_build) }.getOrDefault(false)
    return InstalledAppVersion(
        versionName = info?.versionName?.ifBlank { "0.0.0" } ?: "0.0.0",
        versionCode = info?.longVersionCode ?: 0L,
        packageName = packageName,
        channel = detectBuildChannel(packageName, isCustomBuild),
    )
}

private fun logInfo(message: String, error: Throwable) {
    runCatching { Log.i(CONTROLLER_TAG, message, error) }
}

private fun logWarn(message: String, error: Throwable) {
    runCatching { Log.w(CONTROLLER_TAG, message, error) }
}
