package io.github.taosama.collie.notification.vivo

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.graphics.drawable.Icon
import android.os.Bundle
import android.util.Log
import io.github.taosama.collie.R
import io.github.taosama.collie.diagnostics.readRomProperties
import io.github.taosama.collie.notification.Notice
import io.github.taosama.collie.notification.actionKey
import io.github.taosama.collie.notification.distinctChoiceLabels
import io.github.taosama.collie.notification.islandSubtitle
import io.github.taosama.collie.notification.notificationActions
import io.github.taosama.collie.notification.visibleCopy
import io.github.taosama.collie.sync.DecisionAction
import io.github.taosama.collie.ui.Routes
import java.lang.reflect.InvocationTargetException

/**
 * Mirrors the primary Collie attention [Notice] onto a vivo SuperX island card.
 *
 * This is a thin vendor adapter over the existing notification content and decision actions:
 * it never fetches data or talks to the Hub itself. [publishLive] is invoked from
 * `LiveNotifications`' render loop with the compact status capsule selected from the four web
 * aligned counters. When SuperX is unavailable (non-whitelisted applicationId, pre-OriginOS-6 ROM,
 * or scene registration rejected) it returns false and the render loop skips the island surface;
 * the per-decision reminder cards and the four-counter keep-alive bar are published independently.
 * Card updates and withdrawal are driven by the same render diff that owns those notifications.
 *
 * The capability probe, the hidden scene-registration call and the binder post are constructor
 * seams with production defaults; unit tests inject recording fakes because the vivo framework
 * APIs do not exist under Robolectric.
 */
internal class VivoSuperXNotifier(
    private val context: Context,
    private val supportProbe: (Context) -> Boolean = ::defaultSuperXSupportProbe,
    private val sceneRegistrar: (NotificationManager, String) -> Boolean = ::registerSuperXScenes,
    private val cardPoster: (NotificationManager, Notification) -> Unit = { manager, notification ->
        manager.notify(VivoSuperX.TAG, VivoSuperX.NOTIFICATION_ID, notification)
    },
) {

    private val app = context.applicationContext
    private val manager = requireNotNull(
        app.getSystemService(NotificationManager::class.java),
    ) { "NotificationManager unavailable" }

    private val brandIcon: Icon = Icon.createWithResource(app, R.mipmap.ic_collie)

    /**
     * One-shot capability gate for this process: whitelisted package id + OriginOS generation.
     * The default probe spawns `getprop` on a whitelisted device, so its result is cached for the
     * notifier's lifetime instead of re-probing on every card render.
     */
    private val supported: Boolean by lazy { supportProbe(app) }

    /** Logical render tag of the card currently mirrored (the SuperX id itself is fixed). */
    private var activeTag: String? = null

    /** Monotonic operation/changedRecord tokens for create/update/end posts. */
    private val clock = SuperXCardClock()

    /** Recipe of the last posted card, reused to emit the protocol END post with the same body. */
    private var lastCard: LastCard? = null

    private data class LastCard(
        val spec: SuperXCardSpec,
        val cardClick: PendingIntent,
        val buttonIntents: List<PendingIntent>,
    )

    /**
     * Build and post the SuperX mirror for [notice] bound to [scope].
     *
     * [capsule] is the compact island status text (e.g. `2待确认`) produced from the same four
     * counters the home screen and the keep-alive bar use; it fills both the capsule and the
     * focus card's right status. Decision button labels are shortened for the island slots while
     * the full option text stays in the delivered PendingIntent extra.
     *
     * @return true if the island card was posted; false when the island cannot be hosted.
     */
    fun publishLive(tag: String, notice: Notice, scope: String, capsule: String): Boolean {
        if (!supported) return false
        if (!sceneRegistrar(manager, app.packageName)) {
            endCard()
            activeTag = null
            lastCard = null
            return false
        }
        return try {
            val actions = notice.pending?.notificationActions().orEmpty()
            val buttonLabels = distinctChoiceLabels(
                actions.map { it.choice },
                app.getString(R.string.decision_acknowledged),
            ).orEmpty()
            val copy = notice.visibleCopy(stale = false)
            val spec = buildSuperXCardSpec(
                title = copy.title.resolve(app),
                // Same second-line contract as the Xiaomi standard carrier: the task subtitle
                // first, truncated to the SuperX body budget; the count capsule stays in the
                // right/capsule fields and is not repeated in the body.
                body = notice.islandSubtitle().resolve(app),
                brand = app.getString(R.string.notification_brand),
                status = capsule,
                hint = app.getString(R.string.notification_look),
                buttons = buttonLabels,
            )
            // Tapping the expanded card body opens the same Collie route as the ordinary
            // notification content intent (decision page / session / task).
            val cardClick = Routes.pendingIntent(app, notice.route, scope)
            val buttonIntents = if (buttonLabels.isEmpty()) emptyList() else actions.mapIndexed { index, action ->
                superXDecisionPendingIntent(app, scope, action, index)
            }
            // The SuperX service keeps one card per (tag, id) and drives it through the
            // operation lifecycle: the first mirror is CREATE, every later render of the same
            // logical tag (pending count changed, primary decision replaced) is UPDATE with a
            // growing changedRecord. Re-posting CREATE with the same record can leave the hosted
            // island showing the stale body after an in-app decision.
            val lifecycle = clock.forTag(activeTag, tag)
            ensureChannel()
            val notification = buildCardNotification(
                spec, brandIcon, cardClick, buttonIntents, lifecycle,
            )
            cardPoster(manager, notification)
            activeTag = tag
            lastCard = LastCard(spec, cardClick, buttonIntents)
            Log.i(
                VivoSuperX.LOG_TAG,
                "SuperX card posted tag=$tag pkg=${app.packageName} " +
                    "operation=${lifecycle.operation} record=${lifecycle.changedRecord} " +
                    "template=${if (spec.buttons.isNotEmpty()) VivoSuperX.TEMPLATE_BUTTONS else VivoSuperX.TEMPLATE_FOCUS} " +
                    "buttons=${spec.buttons.size} title=${spec.title}",
            )
            true
        } catch (error: SecurityException) {
            Log.w(VivoSuperX.LOG_TAG, "SuperX notify rejected by permission", error)
            endCard()
            activeTag = null
            lastCard = null
            false
        } catch (error: RuntimeException) {
            // Bundle parceling / system rejection surfaces as RuntimeException on the binder call.
            Log.w(VivoSuperX.LOG_TAG, "SuperX card build or post failed", error)
            endCard()
            activeTag = null
            lastCard = null
            false
        }
    }

    /** Withdraw the mirrored card when its render tag leaves the desired set. */
    fun cancel(tag: String) {
        if (activeTag == tag) {
            endCard()
            activeTag = null
            lastCard = null
        }
    }

    /**
     * Whether [tag]'s mirror is currently posted and still present in NotificationManager.
     * Lets the render loop apply its unchanged-publication throttle to the SuperX card even
     * though the ordinary `collie-live/<scope>` notification was withdrawn.
     */
    fun isMirroring(tag: String): Boolean {
        if (activeTag != tag) return false
        return try {
            manager.activeNotifications.any { posted ->
                posted.tag == VivoSuperX.TAG && posted.id == VivoSuperX.NOTIFICATION_ID
            }
        } catch (error: RuntimeException) {
            Log.w(VivoSuperX.LOG_TAG, "Could not inspect the active SuperX card", error)
            false
        }
    }

    /** Withdraw the mirrored card unconditionally (unpair / permission loss / clear). */
    fun clear() {
        endCard()
        activeTag = null
        lastCard = null
    }

    private fun ensureChannel() {
        // Re-write name/description on every launch so localised labels stay current, matching
        // the ordinary notification channels; importance/visibility are fixed at creation.
        val channel = manager.getNotificationChannel(VivoSuperX.CHANNEL_ID)
            ?: NotificationChannel(
                VivoSuperX.CHANNEL_ID,
                app.getString(R.string.notification_superx_channel),
                NotificationManager.IMPORTANCE_HIGH,
            )
        channel.name = app.getString(R.string.notification_superx_channel)
        channel.description = app.getString(R.string.notification_superx_description)
        channel.lockscreenVisibility = Notification.VISIBILITY_PUBLIC
        manager.createNotificationChannel(channel)
    }

    /**
     * Build the carrier Notification for one lifecycle post. Create/update/end share the same
     * body assembly; only the lifecycle tokens differ.
     */
    private fun buildCardNotification(
        spec: SuperXCardSpec,
        brandIcon: Icon,
        cardClick: PendingIntent,
        buttonIntents: List<PendingIntent>,
        lifecycle: SuperXCardLifecycle,
    ): Notification = Notification.Builder(app, VivoSuperX.CHANNEL_ID)
        .setSmallIcon(R.drawable.ic_collie_notification)
        .setContentTitle(spec.title)
        .setContentText(spec.content)
        .setContentIntent(cardClick)
        .setOngoing(true)
        .setOnlyAlertOnce(true)
        .addExtras(buildExtras(spec, brandIcon, cardClick, buttonIntents, lifecycle))
        .build()

    /**
     * Withdraw the mirrored card through the vendor lifecycle: re-post the last card body with
     * operation=2 so the SuperX service tears down its hosted island state, then cancel the
     * carrier record so the shade row cannot outlive the island. This END-then-cancel sequence
     * is the one observed to unmount the card on OriginOS 6; a bare cancel only removes the NMS
     * record and was observed to leave the system-hosted island on screen. When no recipe exists
     * (process restarted) or the END post is rejected, the bare cancel is the fallback.
     */
    private fun endCard() {
        val card = lastCard
        if (card != null) {
            try {
                val lifecycle = clock.end()
                val notification = buildCardNotification(
                    card.spec,
                    brandIcon,
                    card.cardClick,
                    card.buttonIntents,
                    lifecycle,
                )
                cardPoster(manager, notification)
                Log.i(
                    VivoSuperX.LOG_TAG,
                    "SuperX card ended operation=${lifecycle.operation} record=${lifecycle.changedRecord}",
                )
            } catch (error: RuntimeException) {
                Log.w(VivoSuperX.LOG_TAG, "SuperX end post failed; cancelling carrier", error)
            }
        }
        cancelCarrier()
    }

    private fun cancelCarrier() {
        try {
            // The system may rewrite the record tag to VIVO_SUPERX_TAG; cancel both forms.
            manager.cancel(VivoSuperX.TAG, VivoSuperX.NOTIFICATION_ID)
            manager.cancel(VivoSuperX.NOTIFICATION_ID)
        } catch (error: RuntimeException) {
            Log.w(VivoSuperX.LOG_TAG, "Could not cancel the SuperX card", error)
        }
    }

    /**
     * Assemble the full SuperX extras bundle. Field layout matches the protocol behaviour
     * verified on the target OriginOS 6 device: equal-length button icon list with nulls for
     * text-only buttons, and an explicit island.template equal to the top-level template
     * (otherwise tapping the capsule cannot resolve the expanded card and the island vanishes).
     */
    private fun buildExtras(
        spec: SuperXCardSpec,
        icon: Icon,
        cardClick: PendingIntent,
        buttonIntents: List<PendingIntent>,
        lifecycle: SuperXCardLifecycle,
    ): Bundle {
        val buttonCard = spec.buttons.isNotEmpty()
        val template = if (buttonCard) VivoSuperX.TEMPLATE_BUTTONS else VivoSuperX.TEMPLATE_FOCUS
        val p = VivoSuperX.PREFIX
        val islandPrefix = VivoSuperX.ISLAND_PREFIX

        val baseInfos = Bundle().apply {
            putParcelable(p + "baseInfos.icon", icon)
            putCharSequence(p + "baseInfos.title", spec.title)
            putCharSequence(p + "baseInfos.content", spec.content)
            if (buttonCard) putInt(p + "baseInfos.subInfo", BASE_SUB_INFO_NONE)
        }

        val infos = Bundle()
        if (buttonCard) {
            val buttonColors = ArrayList<Int>()
            val textColors = ArrayList<Int>()
            // The protocol indexes icon and text lists by position: text-only buttons occupy a
            // null icon slot. The element type must be nullable (Icon?) so add(null) compiles;
            // generic erasure keeps the null slot in the parceled ArrayList exactly like the
            // verified Java reference, and Bundle writes/reads null parcelables fine.
            val buttonIcons = ArrayList<Icon?>()
            spec.buttons.indices.forEach { index ->
                buttonColors.add(VivoSuperX.BUTTON_COLORS[index % VivoSuperX.BUTTON_COLORS.size])
                textColors.add(VivoSuperX.BUTTON_TEXT_COLOR)
                buttonIcons.add(null)
            }
            infos.putInt(p + "infos.btnType", VivoSuperX.BTN_TYPE_FILLED)
            infos.putStringArrayList(p + "infos.btnTextList", ArrayList(spec.buttons))
            infos.putParcelableArrayList(p + "infos.btnIconList", buttonIcons)
            infos.putIntegerArrayList(p + "infos.btnTextColorList", textColors)
            infos.putIntegerArrayList(p + "infos.btnColorList", buttonColors)
            infos.putParcelableArrayList(p + "infos.btnClickRespList", ArrayList(buttonIntents))
        } else {
            infos.putParcelable(p + "infos.dirIcon", icon)
            infos.putString(p + "infos.mainHighlightText", spec.highlight)
            infos.putString(p + "infos.mainNormalText", spec.normal)
            infos.putString(p + "infos.dirSubText", spec.sub)
            infos.putString(p + "infos.dirAssistText", spec.assist)
            infos.putInt(p + "infos.dirAssistType", ASSIST_TYPE_TEXT)
            // Template 5 compatibility fields.
            infos.putParcelable(p + "infos.navIcon", icon)
            infos.putString(p + "infos.navMsg", spec.sub)
        }

        val shortInfos = Bundle().apply {
            putParcelable(p + "shortInfos.icon", icon)
            putParcelable(p + "shortInfos.image", icon)
            putParcelable(p + "shortInfos.imageClickResp", cardClick)
            putString(p + "shortInfos.describeShort", spec.left)
            putString(p + "shortInfos.coreInfoShort", spec.right)
        }

        val capsule = Bundle().apply {
            putInt(p + "capsule.state", CAPSULE_STATE_NORMAL)
            putParcelable(p + "capsule.icon", icon)
            putString(p + "capsule.content", spec.right)
            putParcelable(p + "capsule.clickResp", cardClick)
        }

        val leftInfo = Bundle().apply {
            putParcelable(islandPrefix + "leftInfo.icon", icon)
            putCharSequence(islandPrefix + "leftInfo.content", spec.left)
        }
        val rightInfo = Bundle().apply {
            putCharSequence(islandPrefix + "rightInfo.capsuleContent", spec.right)
            putInt(islandPrefix + "rightInfo.capsuleBgColor", VivoSuperX.CAPSULE_BACKGROUND)
            putCharSequence(islandPrefix + "rightInfo.content", spec.right)
            putParcelable(islandPrefix + "rightInfo.icon", icon)
        }

        val eventInfo = """{"mode":"single","serviceCode":"${VivoSuperX.SCENE_NAVIGATION}","source":"collie"}"""
        val island = Bundle().apply {
            putInt(islandPrefix + "leftTemplate", VivoSuperX.ISLAND_LEFT_ICON_TEXT)
            putBundle(islandPrefix + "leftInfo", leftInfo)
            putInt(islandPrefix + "rightTemplate", VivoSuperX.ISLAND_RIGHT_CAPSULE_TEXT)
            putBundle(islandPrefix + "rightInfo", rightInfo)
            putInt(islandPrefix + "islandClick", VivoSuperX.ISLAND_CLICK_SHOW_CARD)
            putParcelable(islandPrefix + "clickResp", cardClick)
            putInt(islandPrefix + "template", template)
            putBundle(islandPrefix + "baseInfos", baseInfos)
            putBundle(islandPrefix + "infos", infos)
            putInt(islandPrefix + "priority", ISLAND_PRIORITY)
            putInt(islandPrefix + "islandType", ISLAND_TYPE)
            putBoolean(islandPrefix + "forceShow", true)
            putBoolean(islandPrefix + "forceShowCard", false)
            putBoolean(islandPrefix + "dismissCard", false)
            putBoolean(islandPrefix + "showBarWhenCard", false)
            putString(islandPrefix + "landingInfo", """{"type":"app","pkn":"${app.packageName}"}""")
            putString(islandPrefix + "eventInfo", eventInfo)
            putString(islandPrefix + "callbackInfos", """{"serviceCodes":["${VivoSuperX.SCENE_NAVIGATION}"]}""")
        }

        return Bundle().apply {
            putInt(p + "operation", lifecycle.operation)
            putBoolean(p + "showNotify", true)
            putInt(p + "template", template)
            putString(p + "scene", VivoSuperX.SCENE_NAVIGATION)
            putParcelable(p + "clickResp", cardClick)
            putBoolean(p + "sound", false)
            putBoolean(p + "disableInvertColor", true)
            putInt(p + "changedRecord", lifecycle.changedRecord)
            putInt(p + "displays", VivoSuperX.DISPLAYS_ISLAND_SURFACES)
            putBundle(p + "baseInfos", baseInfos)
            putBundle(p + "infos", infos)
            putBundle(p + "shortInfos", shortInfos)
            putBundle(p + "capsule", capsule)
            putBundle(p + "island", island)
            putString(p + "eventInfo", eventInfo)
        }
    }

    private companion object {
        const val BASE_SUB_INFO_NONE = 0
        const val ASSIST_TYPE_TEXT = 1
        const val CAPSULE_STATE_NORMAL = 1
        const val ISLAND_PRIORITY = 4
        const val ISLAND_TYPE = 2
    }
}

/**
 * Build the broadcast PendingIntent for one SuperX template-8 button.
 *
 * The request code is fixed per button slot ([VivoSuperX.BUTTON_REQUEST_BASE] + index) and
 * `Intent.filterEquals` compares action/component/data/categories but not extras, so the system
 * reuses one PendingIntent record per slot across successive decision cards.
 * `FLAG_UPDATE_CURRENT` is therefore required to refresh the identity extras (decision id,
 * action key, choice); without it the second card's buttons would deliver the previous decision.
 * Distinct request codes per slot keep the three button records from collapsing into one.
 */
internal fun superXDecisionPendingIntent(
    context: Context,
    scope: String,
    action: DecisionAction,
    index: Int,
): PendingIntent {
    val intent = Intent(context, SuperXDecisionReceiver::class.java).apply {
        setAction(SuperXDecisionReceiver.ACTION_SUPERX_DECISION)
        putExtra(SuperXDecisionReceiver.EXTRA_SCOPE, scope)
        putExtra(SuperXDecisionReceiver.EXTRA_DECISION_ID, action.id)
        putExtra(SuperXDecisionReceiver.EXTRA_ACTION_KEY, action.actionKey())
        putExtra(SuperXDecisionReceiver.EXTRA_CHOICE, action.choice)
    }
    return PendingIntent.getBroadcast(
        context,
        VivoSuperX.BUTTON_REQUEST_BASE + index,
        intent,
        PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )
}

/**
 * Default capability probe for the SuperX mirror: whitelisted package id plus OriginOS
 * generation >= 16. Non-whitelisted identities (the default Collie package and every CI/release
 * build) short-circuit before spawning `getprop`, so the adapter stays dormant at zero cost.
 */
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

/**
 * Reflectively register [packageName] for every SuperX scene through the hidden
 * `setSuperXInfosSceneList` API. The hidden entry authorizes by applicationId and only accepts
 * whitelisted ids; a rejected invocation means the SuperX entry will strip the card, so the
 * render loop skips the island surface for this render.
 */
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
    // The hidden method is void on the verified ROM (invoke yields null); a Boolean false
    // means registration was rejected, so the caller falls back to the ordinary card.
    if (result is Boolean && !result) {
        Log.w(VivoSuperX.LOG_TAG, "setSuperXInfosSceneList returned false pkg=$packageName")
        return false
    }
    Log.i(
        VivoSuperX.LOG_TAG,
        "setSuperXInfosSceneList accepted result=$result pkg=$packageName " +
            "scenes=${VivoSuperX.SCENES.size}",
    )
    true
} catch (error: InvocationTargetException) {
    Log.w(VivoSuperX.LOG_TAG, "setSuperXInfosSceneList rejected: ${error.cause}", error.cause)
    false
} catch (error: Exception) {
    Log.w(VivoSuperX.LOG_TAG, "setSuperXInfosSceneList unavailable", error)
    false
}
