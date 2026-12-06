package io.github.taosama.collie.notification.vivo

import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.util.Log
import io.github.taosama.collie.R
import io.github.taosama.collie.diagnostics.VIVO_OS_VERSION
import io.github.taosama.collie.diagnostics.readRomProperties
import io.github.taosama.collie.notification.actionKey
import io.github.taosama.collie.notification.decisionActionUri
import io.github.taosama.collie.sync.DecisionAction
import java.lang.reflect.InvocationTargetException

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

    // notification.superx.operation lifecycle: the SuperX service keeps its own card state
    // machine keyed by (tag, id); re-posting the same card must move it through update/end
    // instead of repeating create.
    const val OPERATION_CREATE = 0
    const val OPERATION_UPDATE = 1
    const val OPERATION_END = 2

    // The vendor card shares its text and actions across surfaces. Only the status bar
    // gets the detailed card; Android's carrier supplies the redacted lock-screen copy.
    const val DISPLAY_BIT_STATUS_BAR = 0x100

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
        "TIMER", "RIDE_GUIDE", "CRITICAL", "SHOW", "COURSE",
    )

    /** Filled button colours (WCAG AA >= 5.0:1 against white), matched positionally to <= 3 labels. */
    val BUTTON_COLORS = intArrayOf(0xFF1D4ED8.toInt(), 0xFFB45309.toInt(), 0xFFB91C1C.toInt())
    const val BUTTON_TEXT_COLOR = 0xFFFFFFFF.toInt()

    /** Right-island capsule backgrounds by tone (all WCAG AA >= 5.0:1 against white). */
    const val CAPSULE_BACKGROUND = 0xFF1D4ED8.toInt()
    const val CAPSULE_PENDING = 0xFFB45309.toInt()
    const val CAPSULE_REPLY = 0xFF6D28D9.toInt()
    const val CAPSULE_ANOMALY = 0xFFB91C1C.toInt()

    const val SCENE_NAVIGATION = "NAVIGATION"

    /**
     * Resolve the configured SuperX scene code, falling back to [SCENE_NAVIGATION] when blank.
     * Kept build-configurable so a local profile can match whichever scene its allow-listed
     * applicationId is authorized for.
     */
    fun resolveScene(raw: String?): String =
        raw?.trim()?.takeIf { it.isNotEmpty() } ?: SCENE_NAVIGATION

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
 *
 * Template 9 lays `mainHighlightText` (large bold title) and `mainNormalText` (smaller grey
 * summary) out as one inline rich-text flow: with the raw body the summary's opening runs beside
 * the title on the first line and the rest wraps awkwardly to a second line. A leading line
 * break moves the whole summary onto its own line at the text column, and the length cap keeps it
 * to the card's two grey lines (the renderer ellipsizes anyway).
 */
internal fun buildSuperXCardSpec(
    title: String,
    body: String,
    brand: String,
    status: String,
    hint: String,
    buttons: List<String>,
    subText: String = status,
): SuperXCardSpec {
    val safeTitle = title.ifBlank { brand }
    val safeBody = body.ifBlank { safeTitle }
    val safeStatus = status.ifBlank { brand }
    return SuperXCardSpec(
        title = safeTitle,
        content = safeBody,
        left = brand,
        right = safeStatus,
        highlight = capSuperXHighlight(safeTitle, MAX_SUPERX_HIGHLIGHT_UNITS),
        normal = "\n" + capSuperXBody(safeBody, MAX_SUPERX_BODY_CHARS),
        sub = subText.ifBlank { safeStatus },
        assist = hint.ifBlank { safeBody },
        buttons = buttons.map { it.trim() }.filter { it.isNotEmpty() }.take(VivoSuperX.MAX_BUTTONS),
    )
}

/**
 * Caps the template-9 `mainHighlightText` to a single visual line so it does not wrap onto line 2
 * and push `mainNormalText` off the two-line rich-text slot.
 *
 * OriginOS 6 renders `mainHighlightText` at ~26sp bold where one line fits ~6 CJK glyphs or
 * `"collie · server"` (~30 width units: CJK/wide/ellipsis = 5, middle dot = 3, ASCII = 2, space = 1).
 * For multi-group running headlines (`"collie · server 3 · 跨项目 2 · 其余 1"`) that overflow one
 * line, drop the trailing group counts/list first so `"collie · server"` renders cleanly without
 * an awkward mid-word ellipsis.
 */
internal fun capSuperXHighlight(title: String, maxUnits: Int = MAX_SUPERX_HIGHLIGHT_UNITS): String {
    if (superXWidthUnits(title) <= maxUnits) return title
    val firstGroup = title.substringBefore(" · 跨项目 ")
        .substringBefore(" · 其余 ")
        .let { head ->
            val countSplit = Regex("""\s+\d+(?:\s+·\s+.*)?$""").find(head)
            if (countSplit != null && countSplit.range.first > 0) head.substring(0, countSplit.range.first) else head
        }
        .trim()
    val candidate = if (firstGroup.isNotEmpty() && firstGroup != title) firstGroup else title
    if (superXWidthUnits(candidate) <= maxUnits) return candidate
    var units = 0
    var i = 0
    val budget = (maxUnits - SUPERX_WIDE_UNITS).coerceAtLeast(1)
    while (i < candidate.length) {
        val cp = candidate.codePointAt(i)
        val w = superXCharUnits(cp)
        if (units + w > budget) {
            return candidate.substring(0, i).trimEnd(' ', '·') + "…"
        }
        units += w
        i += Character.charCount(cp)
    }
    return candidate
}

private fun superXWidthUnits(text: String): Int {
    var units = 0
    var i = 0
    while (i < text.length) {
        val cp = text.codePointAt(i)
        units += superXCharUnits(cp)
        i += Character.charCount(cp)
    }
    return units
}

private fun superXCharUnits(cp: Int): Int = when {
    cp == ' '.code -> 1
    cp == '·'.code -> 3
    cp == '…'.code || cp > 0x7F -> SUPERX_WIDE_UNITS
    else -> 2
}

/** Caps the focus-card summary by code points, appending an ellipsis when truncated. */
private fun capSuperXBody(body: String, limit: Int): String {
    if (body.codePointCount(0, body.length) <= limit) return body
    return body.substring(0, body.offsetByCodePoints(0, limit - 1)) + "…"
}

private const val SUPERX_WIDE_UNITS = 5

/** Visual-width budget keeping `mainHighlightText` on one line in template 9 (~6 CJK or 15 ASCII). */
internal const val MAX_SUPERX_HIGHLIGHT_UNITS = 30

/** Maximum summary code points carried by the template-9 focus card after the forced line break. */
internal const val MAX_SUPERX_BODY_CHARS = 48

/** One SuperX lifecycle post: the `operation` value and its monotonic `changedRecord`. */
internal data class SuperXCardLifecycle(
    val operation: Int,
    val changedRecord: Int,
)

/**
 * Issues the lifecycle tokens for a single mirrored card within one process.
 *
 * `changedRecord` is an ordering token: the SuperX service discards an update whose record is
 * not greater than the last accepted one, so every create/update/end post gets the next
 * sequence value. The clock starts at zero on process start; after process death the first
 * post is a CREATE over the card the system keeps hosting (the default `dismissWhenKill=false`).
 */
internal class SuperXCardClock {
    private var sequence = 0

    fun create(): SuperXCardLifecycle =
        SuperXCardLifecycle(VivoSuperX.OPERATION_CREATE, ++sequence)

    fun update(): SuperXCardLifecycle =
        SuperXCardLifecycle(VivoSuperX.OPERATION_UPDATE, ++sequence)

    fun end(): SuperXCardLifecycle =
        SuperXCardLifecycle(VivoSuperX.OPERATION_END, ++sequence)

    /**
     * Token for one render of a logical tag: the first mirror of a tag is CREATE, every later
     * render of the same tag (pending count or card body changed) is UPDATE. The SuperX id is
     * fixed, but the caller's tag is the stable vendor-neutral live-notification tag for the
     * scope, so a count change such as 待确认 2 -> 待确认 1 stays on the UPDATE path.
     */
    fun forTag(activeTag: String?, tag: String): SuperXCardLifecycle =
        if (activeTag == tag) update() else create()
}

/**
 * Default capability probe for the SuperX mirror: whitelisted package id plus OriginOS
 * generation >= 16. Non-whitelisted identities (the default Collie package and every CI/release
 * build) short-circuit before spawning `getprop`, so the adapter stays dormant at zero cost.
 */
internal fun defaultSuperXScene(app: Context): String =
    VivoSuperX.resolveScene(app.getString(R.string.vivo_superx_scene))

internal fun defaultSuperXSupportProbe(app: Context): Boolean {
    val pkg = app.packageName
    val allowedPackages = VivoSuperX.parseAllowedPackages(
        app.getString(R.string.vivo_superx_allowed_packages),
    )
    if (!VivoSuperX.isWhitelistedPackage(pkg, allowedPackages)) {
        Log.i(VivoSuperX.LOG_TAG, "SuperX support probe pkg=$pkg not in configured allow-list; adapter dormant")
        return false
    }
    val properties = readRomProperties()
    val major = VivoSuperX.originOsMajorVersion(properties)
    val ok = VivoSuperX.supportsSuperX(properties, pkg, allowedPackages)
    Log.i(
        VivoSuperX.LOG_TAG,
        "SuperX support probe pkg=$pkg originOsGeneration=$major " +
            "allowedCount=${allowedPackages.size} supported=$ok",
    )
    return ok
}

internal fun superXDecisionPendingIntent(
    context: Context,
    scope: String,
    action: DecisionAction,
    index: Int,
): PendingIntent {
    val intent = Intent(context, SuperXDecisionReceiver::class.java).apply {
        setAction(SuperXDecisionReceiver.ACTION_SUPERX_DECISION)
        data = decisionActionUri(scope, action)
        putExtra(SuperXDecisionReceiver.EXTRA_SCOPE, scope)
        putExtra(SuperXDecisionReceiver.EXTRA_DECISION_ID, action.id)
        putExtra(SuperXDecisionReceiver.EXTRA_ACTION_KEY, action.actionKey())
        putExtra(SuperXDecisionReceiver.EXTRA_CHOICE, action.choice)
    }
    return PendingIntent.getBroadcast(
        context,
        VivoSuperX.BUTTON_REQUEST_BASE + index,
        intent,
        PendingIntent.FLAG_IMMUTABLE,
    )
}

internal fun registerSuperXScenes(manager: NotificationManager, packageName: String): Boolean = try {
    val method = NotificationManager::class.java.getDeclaredMethod(
        "setSuperXInfosSceneList",
        List::class.java,
        List::class.java,
        List::class.java,
        List::class.java,
    )
    method.isAccessible = true
    val scenes = ArrayList(VivoSuperX.SCENES)
    val enabled = ArrayList<String>()
    val packages = ArrayList<String>()
    val allowed = ArrayList<String>()
    repeat(VivoSuperX.SCENES.size) {
        enabled.add("true")
        packages.add(packageName)
        allowed.add("true")
    }
    val result = method.invoke(manager, scenes, enabled, packages, allowed)
    if (result is Boolean && !result) {
        Log.w(VivoSuperX.LOG_TAG, "setSuperXInfosSceneList returned false pkg=$packageName")
        return false
    }
    Log.i(
        VivoSuperX.LOG_TAG,
        "setSuperXInfosSceneList accepted result=$result pkg=$packageName scenes=${VivoSuperX.SCENES.size}",
    )
    true
} catch (error: InvocationTargetException) {
    Log.w(VivoSuperX.LOG_TAG, "setSuperXInfosSceneList rejected: ${error.cause}", error.cause)
    false
} catch (error: Exception) {
    Log.w(VivoSuperX.LOG_TAG, "setSuperXInfosSceneList unavailable", error)
    false
}
