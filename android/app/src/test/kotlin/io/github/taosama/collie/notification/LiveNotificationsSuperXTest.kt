package io.github.taosama.collie.notification

import android.Manifest
import android.app.Application
import android.app.Notification
import io.github.taosama.collie.data.BlockedPane
import io.github.taosama.collie.data.CompletedItem
import io.github.taosama.collie.data.Dashboard
import io.github.taosama.collie.data.NodeItem
import io.github.taosama.collie.data.PendingDecision
import io.github.taosama.collie.data.ProjectItem
import io.github.taosama.collie.data.TaskItem
import io.github.taosama.collie.diagnostics.PhoneRom
import io.github.taosama.collie.notification.vivo.SuperXThrottle
import io.github.taosama.collie.notification.vivo.VivoSuperX
import io.github.taosama.collie.notification.vivo.VivoSuperXNotifier
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows
import org.robolectric.annotation.Config
import java.time.Instant

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], application = Application::class)
class LiveNotificationsSuperXTest {

    private val app get() = RuntimeEnvironment.getApplication()
    private val scope = "d".repeat(64)
    private val start = Instant.parse("2026-12-06T13:45:00Z")
    private val p = VivoSuperX.PREFIX

    @Before
    fun grantNotificationPermission() {
        Shadows.shadowOf(app).grantPermissions(Manifest.permission.POST_NOTIFICATIONS)
    }

    @Test
    fun renderWiresSuperXHintCountsAndStructuredPrimaryGroupEndToEnd() {
        var now = start
        val posts = mutableListOf<Notification>()
        val superx = VivoSuperXNotifier(
            context = app,
            supportProbe = { true },
            sceneRegistrar = { _, _ -> true },
            cardPoster = { mgr, notification ->
                posts += notification
                mgr.notify(VivoSuperX.TAG, VivoSuperX.NOTIFICATION_ID, notification)
            },
            throttle = SuperXThrottle(app) { now },
            nowProvider = { now },
        )
        val notifications = LiveNotifications(
            context = app,
            nowProvider = { now },
            superxIsland = superx,
            canPromoteProvider = { true },
            romProvider = { PhoneRom.ORIGIN_OS },
            scheduleFreshness = { _, _, _ -> },
            clearFreshness = {},
        )

        val linux = ProjectItem("p-linux", "collie", context = "~/Workspaces · linux")
        val mac = ProjectItem("p-mac", "collie", context = "~/Workspaces · mac")
        val other = ProjectItem("p-other", "herdr", context = "~/Workspaces · linux")
        val nodes = listOf(
            NodeItem("n1", "linux", online = true),
            NodeItem("n2", "mac", online = true),
            NodeItem("n3", "lab", online = false),
        )
        val completed = listOf(
            CompletedItem("tasks/done/c1.md", "完成 1", start.minusSeconds(600)),
            CompletedItem("tasks/done/c2.md", "完成 2", start.minusSeconds(300)),
        )

        // 1. Running (running:groups): status hint = 进行中, highlight = structured first group,
        //    normal = latest line, dirSubText = live_running_meta, capsule = 进行中 4.
        val runningSnap = Dashboard(
            tasks = listOf(
                TaskItem("tasks/t1.md", title = "任务浮层钉住", status = "work", updatedAt = start, projects = listOf(linux)),
                TaskItem("tasks/t2.md", title = "灵动岛对齐", status = "work", updatedAt = start.minusSeconds(60), projects = listOf(linux)),
                TaskItem("tasks/t3.md", title = "跨项目联调", status = "work", updatedAt = start.minusSeconds(120), projects = listOf(linux, other)),
                TaskItem("tasks/t4.md", title = "构建验证", status = "work", updatedAt = start.minusSeconds(180), projects = listOf(mac)),
            ),
            openTaskCount = 4,
            nodes = nodes,
            completed = completed,
            pendingFetchedAt = start,
            stateFetchedAt = start,
            tasksFetchedAt = start,
            completedFetchedAt = start,
        )
        notifications.render(runningSnap, scope, keepAliveRunning = true, offline = false)
        val runInfos = requireNotNull(posts.last().extras.getBundle(p + "infos"))
        val runShort = requireNotNull(posts.last().extras.getBundle(p + "shortInfos"))
        assertEquals("collie · linux", runInfos.getString(p + "infos.mainHighlightText"))
        assertEquals("进行中", runInfos.getString(p + "infos.dirAssistText"))
        assertEquals("进行中 4 · 今日完成 2 · 在线 2/3", runInfos.getString(p + "infos.dirSubText"))
        assertEquals("进行中 4", runShort.getString(p + "shortInfos.coreInfoShort"))
        assert(runInfos.getString(p + "infos.mainNormalText").orEmpty().startsWith("\n最新：任务浮层钉住"))

        // 2. Session (待你回复): status hint = 待你回复, numbered title kept verbatim.
        now = now.plusSeconds(15)
        val sessionSnap = runningSnap.copy(
            blocked = listOf(
                BlockedPane(
                    id = "pane-1",
                    title = "HyperOS 3 · 灵动岛适配",
                    summary = "确认是否继续",
                    at = now,
                ),
            ),
            pendingFetchedAt = now,
            stateFetchedAt = now,
            tasksFetchedAt = now,
            completedFetchedAt = now,
        )
        notifications.render(sessionSnap, scope, keepAliveRunning = true, offline = false)
        val sessionInfos = requireNotNull(posts.last().extras.getBundle(p + "infos"))
        assertEquals("HyperOS 3 · 灵动岛适配", sessionInfos.getString(p + "infos.mainHighlightText"))
        assertEquals("待你回复", sessionInfos.getString(p + "infos.dirAssistText"))

        // 3. Anomaly (任务异常): status hint = 任务异常, numbered title with 异常 kept verbatim.
        now = now.plusSeconds(15)
        val anomalySnap = runningSnap.copy(
            tasks = listOf(
                TaskItem("tasks/pr128.md", title = "PR 128 · 同步超时", status = "offline", updatedAt = now),
            ),
            openTaskCount = 1,
            pendingFetchedAt = now,
            stateFetchedAt = now,
            tasksFetchedAt = now,
            completedFetchedAt = now,
        )
        notifications.render(anomalySnap, scope, keepAliveRunning = true, offline = false)
        val anomalyInfos = requireNotNull(posts.last().extras.getBundle(p + "infos"))
        assertEquals("PR 128 · 同步超时 异常", anomalyInfos.getString(p + "infos.mainHighlightText"))
        assertEquals("任务异常", anomalyInfos.getString(p + "infos.dirAssistText"))

        // 4. Buttonless Decision (待你确认): status hint = 待你确认, full title kept verbatim.
        now = now.plusSeconds(15)
        val decisionSnap = runningSnap.copy(
            pending = listOf(
                PendingDecision(
                    id = "e128",
                    taskTitle = "批准 PR 128 · 生产发布？",
                    summary = "批准 PR 128 · 生产发布？",
                    at = now,
                ),
            ),
            pendingFetchedAt = now,
            stateFetchedAt = now,
            tasksFetchedAt = now,
            completedFetchedAt = now,
        )
        notifications.render(decisionSnap, scope, keepAliveRunning = true, offline = false)
        val decisionInfos = requireNotNull(posts.last().extras.getBundle(p + "infos"))
        assertEquals("批准 PR 128 · 生产发布？", decisionInfos.getString(p + "infos.mainHighlightText"))
        assertEquals("待你确认", decisionInfos.getString(p + "infos.dirAssistText"))
    }
}
