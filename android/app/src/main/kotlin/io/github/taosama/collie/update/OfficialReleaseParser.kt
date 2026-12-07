package io.github.taosama.collie.update

import io.github.taosama.collie.diagnostics.PhoneRom
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject
import java.io.IOException
import java.util.Locale

private val ANDROID_TAG_REGEX = Regex("""^android-v(\d+)\.(\d+)\.(\d+)$""")
private val VERSION_NAME_REGEX = Regex("""^v?(\d+)\.(\d+)\.(\d+)(?:-[A-Za-z0-9._-]+)?$""")
private val SHA256_LINE_REGEX = Regex("""^([0-9a-fA-F]{64})\s+\*?(.+)$""")
private val TRUSTED_DOWNLOAD_HOSTS = setOf(
    "github.com",
    "objects.githubusercontent.com",
    "release-assets.githubusercontent.com",
)
private val NEXT_LINK_REGEX = Regex("""<([^>]+)>\s*;\s*rel="next"""")
private const val OFFICIAL_RELEASES_API_PATH = "/repos/$OFFICIAL_REPO_PATH/releases"
private const val MAX_NOTE_LINES = 4

internal fun parseAndroidTag(tag: String): SemVer? {
    val match = ANDROID_TAG_REGEX.matchEntire(tag.trim()) ?: return null
    val major = match.groupValues[1].toIntOrNull() ?: return null
    val minor = match.groupValues[2].toIntOrNull() ?: return null
    val patch = match.groupValues[3].toIntOrNull() ?: return null
    return SemVer(major, minor, patch)
}

internal fun parseVersionName(versionName: String): SemVer? {
    val match = VERSION_NAME_REGEX.matchEntire(versionName.trim()) ?: return null
    val major = match.groupValues[1].toIntOrNull() ?: return null
    val minor = match.groupValues[2].toIntOrNull() ?: return null
    val patch = match.groupValues[3].toIntOrNull() ?: return null
    return SemVer(major, minor, patch)
}

internal fun isCandidateVersionNewer(installed: InstalledAppVersion, candidate: SemVer): Boolean {
    val current = parseVersionName(installed.versionName) ?: return false
    return candidate > current
}

internal fun selectHighestOfficialRelease(releasesJson: String, rom: PhoneRom): OfficialRelease? =
    selectHighestOfficialRelease(listOf(releasesJson), rom)

internal fun selectHighestOfficialRelease(releasesPages: List<String>, rom: PhoneRom): OfficialRelease? {
    var best: OfficialRelease? = null
    for (releasesJson in releasesPages) {
        val array = try {
            JSONArray(releasesJson)
        } catch (_: JSONException) {
            throw IOException("Invalid GitHub Releases JSON")
        }
        for (index in 0 until array.length()) {
            val entry = array.optJSONObject(index) ?: continue
            val parsed = parseReleaseEntry(entry, rom) ?: continue
            if (best == null || parsed.version > best.version) {
                best = parsed
            }
        }
    }
    return best
}

internal fun parseNextReleasesPageUrl(linkHeader: String?): String? {
    if (linkHeader.isNullOrBlank()) return null
    val rawNext = NEXT_LINK_REGEX.find(linkHeader)?.groupValues?.get(1)?.trim() ?: return null
    val parsed = rawNext.toHttpUrlOrNull() ?: return null
    val valid = parsed.isHttps &&
        parsed.host.equals("api.github.com", ignoreCase = true) &&
        parsed.encodedPath.equals(OFFICIAL_RELEASES_API_PATH, ignoreCase = true) &&
        parsed.username.isEmpty() &&
        parsed.password.isEmpty()
    return if (valid) parsed.toString() else null
}

private fun parseReleaseEntry(entry: JSONObject, rom: PhoneRom): OfficialRelease? {
    if (entry.optBoolean("draft", true)) return null
    if (entry.optBoolean("prerelease", true)) return null
    val tag = entry.optString("tag_name").trim()
    val version = parseAndroidTag(tag) ?: return null
    val htmlUrl = trustedReleasePageUrl(entry.optString("html_url"), tag)
    val assets = parseAssets(entry.optJSONArray("assets"))
    val apkAsset = selectOfficialApkAsset(assets, version, rom)
    val checksumAsset = assets.firstOrNull { it.name == CHECKSUM_FILE_NAME }
    val notes = parseReleaseNotes(entry.optString("body"))
    return OfficialRelease(
        tag = tag,
        version = version,
        htmlUrl = htmlUrl,
        notes = notes,
        apkAsset = apkAsset,
        checksumAsset = checksumAsset,
    )
}

private fun parseAssets(array: JSONArray?): List<ReleaseAsset> {
    if (array == null) return emptyList()
    return buildList {
        for (index in 0 until array.length()) {
            val item = array.optJSONObject(index) ?: continue
            val name = item.optString("name").trim()
            val url = item.optString("browser_download_url").trim()
            if (name.isEmpty() || !isTrustedAssetUrl(url)) continue
            add(ReleaseAsset(name = name, downloadUrl = url, sizeBytes = item.optLong("size", 0L).coerceAtLeast(0L)))
        }
    }
}

internal fun selectOfficialApkAsset(
    assets: List<ReleaseAsset>,
    version: SemVer,
    rom: PhoneRom,
): ReleaseAsset? {
    assets.firstOrNull { it.name == UNIVERSAL_APK_NAME }?.let { return it }
    val xiaomiLegacy = "collie-xiaomi-release-v$version.apk"
    val vivoLegacy = "collie-vivo-release-v$version.apk"
    val preferredOrder = when {
        rom == PhoneRom.ORIGIN_OS -> listOf(vivoLegacy, xiaomiLegacy)
        rom.isXiaomi -> listOf(xiaomiLegacy, vivoLegacy)
        else -> listOf(xiaomiLegacy, vivoLegacy)
    }
    for (allowedName in preferredOrder) {
        assets.firstOrNull { it.name == allowedName }?.let { return it }
    }
    return null
}

internal fun parseSha256Sums(content: String, expectedFileName: String): String? {
    for (rawLine in content.lineSequence()) {
        val line = rawLine.trim()
        if (line.isEmpty() || line.startsWith("#")) continue
        val match = SHA256_LINE_REGEX.matchEntire(line) ?: continue
        val digest = match.groupValues[1].lowercase(Locale.ROOT)
        val fileName = match.groupValues[2].trim().removePrefix("./")
        if (fileName == expectedFileName) return digest
    }
    return null
}

internal fun parseReleaseNotes(body: String): List<String> = body.lineSequence()
    .map { line ->
        line.trim()
            .removePrefix("- ")
            .removePrefix("* ")
            .removePrefix("• ")
            .replace(Regex("""^#+\s*"""), "")
            .trim()
    }
    .filter { it.isNotEmpty() && !it.startsWith("```") }
    .take(MAX_NOTE_LINES)
    .toList()

internal fun isTrustedAssetUrl(rawUrl: String): Boolean {
    val parsed = rawUrl.toHttpUrlOrNull() ?: return false
    return parsed.isHttps &&
        parsed.host.lowercase(Locale.ROOT) in TRUSTED_DOWNLOAD_HOSTS &&
        parsed.username.isEmpty() &&
        parsed.password.isEmpty()
}

internal fun trustedReleasePageUrl(rawUrl: String, tag: String): String {
    val fallback = "https://github.com/$OFFICIAL_REPO_PATH/releases/tag/$tag"
    val parsed = rawUrl.trim().toHttpUrlOrNull() ?: return fallback
    val expectedPrefix = "/$OFFICIAL_REPO_PATH/releases/tag/"
    return if (
        parsed.isHttps &&
        parsed.host.equals("github.com", ignoreCase = true) &&
        parsed.encodedPath.startsWith(expectedPrefix, ignoreCase = true)
    ) {
        parsed.toString()
    } else {
        fallback
    }
}
