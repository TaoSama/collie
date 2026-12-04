package io.github.taosama.collie.notification.vivo

import io.github.taosama.collie.diagnostics.VIVO_OS_VERSION

/**
 * vivo OriginOS SuperX (原子岛/超级岛) protocol constants and pure data mapping.
 *
 * The Collie notification pipeline is vendor-neutral: [io.github.taosama.collie.notification.LiveNotifications]
 * keeps posting its ordinary notifications and decision actions. This package only mirrors the
 * primary live [io.github.taosama.collie.notification.Notice] onto a SuperX card on OriginOS 6+
 * devices whose applicationId is in the build-configured SuperX allow-list. The vendor entry
 * authorizes by the sending applicationId rather than the signing certificate, so a debug build
 * signed with the standard debug key works under a configured whitelisted id.
 */
internal object VivoSuperX {
    /** Every SuperX notification must be posted under this tag. */
    const val TAG = "VIVO_SUPERX_TAG"

    /** Fixed id for the single mirrored island card (the island shows one primary card). */
    const val NOTIFICATION_ID = 4101

    /** Dedicated channel so the island card has HIGH importance independent of the live channel. */
    const val CHANNEL_ID = "collie_superx_island"

    const val LOG_TAG = "CollieSuperX"

    const val PREFIX = "notification.superx."
    const val ISLAND_PREFIX = "island.superx."

    // Card body templates (notification.superx.template / island.superx.template).
    const val TEMPLATE_BUTTONS = 8
    const val TEMPLATE_FOCUS = 9

    const val BTN_TYPE_FILLED = 1

    // SuperX template 8 accepts at most three positional button slots. This is the vendor
    // protocol limit; it happens to equal the product's native-choice cap (MAX_NATIVE_CHOICES).
    const val MAX_BUTTONS = 3

    /** Base request code for the per-button decision broadcast PendingIntents (slot index added). */
    const val BUTTON_REQUEST_BASE = 4200

    // Island layout ids.
    const val ISLAND_LEFT_ICON_TEXT = 1
    const val ISLAND_RIGHT_CAPSULE_TEXT = 6
    const val ISLAND_CLICK_SHOW_CARD = 0

    /**
     * Parse the build-injected SuperX allow-list (Gradle property -> string resource). Accepts
     * comma/semicolon/newline separators, trims and de-duplicates. The list is machine-local
     * build configuration and is intentionally absent from the open-source tree: stock builds
     * inject an empty list, so the adapter gate stays closed and the ordinary path is used.
     */
    fun parseAllowedPackages(raw: String?): List<String> =
        raw?.split(',', ';', '\n')
            ?.map { it.trim() }
            ?.filter { it.isNotEmpty() }
            ?.distinct()
            .orEmpty()

    /** All scenes registered through the hidden setSuperXInfosSceneList API. */
    val SCENES = listOf(
        "NAVIGATION", "MOVIE", "HEALTH_REGISTER", "TAXI", "TAKEOUT", "DELIEVERY",
        "CAR_STATE", "METTING", "TRAIN", "FLIGHT", "INCALLING", "VOIPCALL",
        "TIMER", "RIDE_GUIDE", "CRITICAL",
    )

    /** Filled button colours, matched positionally to the (at most 3) button labels. */
    val BUTTON_COLORS = intArrayOf(0xFF1D4ED8.toInt(), 0xFFF0A24A.toInt(), 0xFFE53935.toInt())
    const val BUTTON_TEXT_COLOR = 0xFFFFFFFF.toInt()

    /** Right-island capsule background (Collie brand blue). */
    const val CAPSULE_BACKGROUND = 0xFF1D4ED8.toInt()

    const val SCENE_NAVIGATION = "NAVIGATION"

    fun isWhitelistedPackage(packageName: String, allowedPackages: Collection<String>): Boolean =
        packageName in allowedPackages

    /**
     * Numeric OriginOS generation from `ro.vivo.os.version` (the acceptance device reports
     * "16.0" on OriginOS 6). This is a generation number, distinct from the marketing version
     * in `ro.vivo.os.build.display.id` ("OriginOS 6"); the marketing number must not drive the
     * >= 16 button-template gate. Returns null when the property is absent or unparseable, in
     * which case callers stay on the ordinary notification path.
     */
    fun originOsMajorVersion(properties: Map<String, String>): Int? =
        properties[VIVO_OS_VERSION]
            ?.let { Regex("""\d+""").find(it)?.value?.toIntOrNull() }

    /**
     * SuperX button rows (template 8) and the expandable island card require OriginOS 6 (gen 16)
     * and a sending applicationId present in the build-configured [allowedPackages].
     */
    fun supportsSuperX(
        properties: Map<String, String>,
        packageName: String,
        allowedPackages: Collection<String>,
    ): Boolean =
        isWhitelistedPackage(packageName, allowedPackages) &&
            (originOsMajorVersion(properties) ?: 0) >= 16
}

/**
 * Render-ready SuperX card content. Empty [buttons] selects the text/focus template (9);
 * a non-empty list (truncated to [VivoSuperX.MAX_BUTTONS]) selects the button template (8).
 * All text is already localised by the caller from the existing Notice copy/resources.
 */
internal data class SuperXCardSpec(
    val title: String,
    val content: String,
    val left: String,
    val right: String,
    val highlight: String,
    val normal: String,
    val sub: String,
    val assist: String,
    val buttons: List<String>,
)

/**
 * Map localised notice copy onto the SuperX field shape. Pure on purpose: the Bundle assembly
 * lives in [VivoSuperXNotifier] and is exercised on-device, while this mapping is unit-tested.
 */
internal fun buildSuperXCardSpec(
    title: String,
    body: String,
    brand: String,
    status: String,
    hint: String,
    buttons: List<String>,
): SuperXCardSpec {
    val safeTitle = title.ifBlank { brand }
    val safeBody = body.ifBlank { safeTitle }
    val safeStatus = status.ifBlank { brand }
    return SuperXCardSpec(
        title = safeTitle,
        content = safeBody,
        left = brand,
        right = safeStatus,
        highlight = safeTitle,
        normal = safeBody,
        sub = safeStatus,
        assist = hint.ifBlank { safeBody },
        buttons = buttons.map { it.trim() }.filter { it.isNotEmpty() }.take(VivoSuperX.MAX_BUTTONS),
    )
}
