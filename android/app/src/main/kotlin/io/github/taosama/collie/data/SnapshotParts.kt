package io.github.taosama.collie.data

import org.json.JSONObject
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeParseException

/**
 * Responses from independent Hub feeds, with receipt times local to this device.
 * A failed state frame may contain current machines while herdr's panes are unavailable.
 */
data class SnapshotParts(
    val superView: JSONObject? = null,
    val state: JSONObject? = null,
    val lastGoodState: JSONObject? = null,
    val memory: JSONObject? = null,
    val completed: JSONObject? = null,
    val inbox: JSONObject? = null,
    val timers: JSONObject? = null,
    val asks: Map<String, JSONObject> = emptyMap(),
    val deliveries: Map<String, JSONObject> = emptyMap(),
    val pendingFetchedAt: Instant? = null,
    val stateFetchedAt: Instant? = null,
    val tasksFetchedAt: Instant? = null,
    val inboxFetchedAt: Instant? = null,
    val completedFetchedAt: Instant? = null,
    val timersFetchedAt: Instant? = null,
) {
    fun project(now: Instant = Instant.now(), zone: ZoneId = ZoneId.systemDefault()): Dashboard {
        val stateAvailable = state?.optBoolean("ok") == true
        val paneState = if (stateAvailable) state else lastGoodState
        val panes = paneState.objects("agents").filter { it.string("pane_id").isNotBlank() }
        val paneById = panes.associateBy { it.string("pane_id") }
        val machineState = state?.takeIf { it.optJSONArray("machines") != null } ?: paneState
        val nodes = nodes(machineState, panes, stateAvailable)
        val workers = superView.objects("workers").mapNotNull { worker(it, paneById) }
        val pending = pendingDecisions(superView, now)
        val tasks = taskItems(
            memory, tasksFetchedAt, workers, pending, deliveries,
            pendingFetchedAt,
        )
        val pendingWithTask = pending.map { entry ->
            val task = tasks.firstOrNull { it.decision == entry.id }
                ?: tasks.singleOrNull { entry.task.isNotBlank() && entry.task in it.workerNames }
            val worker = workers.filter {
                it.name == entry.task && (entry.at == null || it.createdAt == null || it.createdAt <= entry.at)
            }.maxByOrNull { it.createdAt ?: Instant.MIN }
            entry.copy(
                taskPath = task?.path.orEmpty(),
                machineId = task?.machineId ?: worker?.machineId.orEmpty(),
            )
        }
        return Dashboard(
            pending = pendingWithTask,
            blocked = blockedPanes(panes, nodes, tasks, asks),
            tasks = tasks,
            leaders = leaders(superView, nodes, paneById, tasks),
            inbox = inboxItems(inbox),
            completed = completedItems(completed, now, zone),
            nodes = nodes,
            timers = timers(timers),
            inboxChannels = inboxChannels(inbox),
            workbenchEnabled = superView?.optBoolean("workbench") == true,
            stateAvailable = stateAvailable,
            pendingFetchedAt = pendingFetchedAt,
            stateFetchedAt = stateFetchedAt,
            tasksFetchedAt = tasksFetchedAt,
            inboxFetchedAt = inboxFetchedAt,
            completedFetchedAt = completedFetchedAt,
            timersFetchedAt = timersFetchedAt,
        )
    }
}

private fun pendingDecisions(payload: JSONObject?, now: Instant): List<PendingDecision> =
    payload.objects("pending").mapNotNull { entry ->
        val id = entry.string("id")
        val at = entry.instant("at")
        val check = entry.optBoolean("check")
        val requireChoice = entry.optBoolean("require_choice")
        val options = entry.strings("options")
        if (id.isBlank() || (!check && options.isEmpty())) return@mapNotNull null
        PendingDecision(
            id = id,
            summary = entry.string("summary"),
            task = entry.string("task"),
            check = check,
            at = at,
            options = options,
            requireChoice = requireChoice,
            explicit = entry.optBoolean("explicit"),
        ).takeUnless { it.expiresAt?.isBefore(now) == true }
    }.distinctBy { it.id }

private fun blockedPanes(
    panes: List<JSONObject>,
    nodes: List<NodeItem>,
    tasks: List<TaskItem>,
    asks: Map<String, JSONObject>,
): List<BlockedPane> = panes.filter {
    it.string("status") == "blocked" && !it.optBoolean("archived")
}.map { pane ->
    val id = pane.string("pane_id")
    val ask = asks[id]?.takeIf { it.optBoolean("asking") }
    val approval = ask?.optJSONObject("approval")
    val machineId = machineKey(pane.string("machine"))
    BlockedPane(
        id = id,
        title = approval.string("title").ifBlank {
            pane.string("topic").ifBlank { pane.string("name").ifBlank { pane.string("title") } }
        }.ifBlank { "终端卡点" },
        summary = approval.string("question"),
        machineId = machineId,
        machineName = nodes.firstOrNull { it.id == machineId }?.name.orEmpty(),
        sig = ask.string("sig"),
        at = pane.instant("human_at"),
        taskPath = tasks.singleOrNull { id in it.workerPanes }?.path.orEmpty(),
    )
}.distinctBy { it.id }

private fun nodes(state: JSONObject?, panes: List<JSONObject>, stateAvailable: Boolean): List<NodeItem> {
    val counts = panes.groupingBy { machineKey(it.string("machine")) }.eachCount()
    return state.objects("machines").mapNotNull { node ->
        val local = node.optBoolean("local")
        val id = if (local) LOCAL_NODE_ID else node.string("id")
        if (id.isBlank()) return@mapNotNull null
        NodeItem(
            id = id,
            name = node.string("name").ifBlank { if (local) "Hub" else id },
            os = node.string("os"),
            version = node.string("version"),
            local = local,
            online = if (local) stateAvailable else node.optBoolean("online"),
            sessions = counts[id] ?: 0,
        )
    }.distinctBy { it.id }
}

private fun leaders(
    payload: JSONObject?,
    nodes: List<NodeItem>,
    panes: Map<String, JSONObject>,
    tasks: List<TaskItem>,
): List<LeaderItem> = payload.objects("leaders").mapNotNull { leader ->
    val id = leader.string("id")
    if (id.isBlank()) return@mapNotNull null
    val paneId = leader.string("pane")
    val machineName = leader.string("machine_name")
    val machineId = panes[paneId]?.let { machineKey(it.string("machine")) }
        ?: nodes.singleOrNull { it.name == machineName }?.id.orEmpty()
    val decisionId = leader.string("decision")
    val task = tasks.singleOrNull {
        (decisionId.isNotBlank() && it.decision == decisionId) || paneId in it.workerPanes
    }
    LeaderItem(
        id = id,
        title = leader.string("title"),
        state = leader.string("state"),
        note = leader.string("note").ifBlank { leader.string("evidence") },
        parent = leader.string("parent"),
        card = leader.string("card"),
        decision = decisionId,
        pane = paneId,
        machineName = machineName,
        progress = leader.optJSONObject("progress")?.let(::leaderProgress),
        children = leader.optJSONObject("child_counts")?.let {
            ChildCounts(it.optInt("completed", -1), it.optInt("total", -1))
        }?.takeIf { it.total > 0 && it.completed in 0..it.total },
        machineId = machineId,
        taskPath = task?.path.orEmpty(),
    )
}.distinctBy { it.id }

private fun leaderProgress(payload: JSONObject): LeaderProgress = LeaderProgress(
    observedAt = payload.instant("observed_at"),
    runs = payload.objects("runs").mapNotNull { run ->
        val id = run.string("run")
        if (id.isBlank()) return@mapNotNull null
        WorkflowRun(
            id = id,
            state = run.string("state"),
            started = run.optInt("started", -1),
            completed = run.optInt("completed", -1),
            failed = run.optInt("failed", -1),
            total = (run.opt("total") as? Number)?.toInt(),
            partial = run.optBoolean("partial"),
        )
    },
    state = payload.string("state"),
)

internal fun machineKey(raw: String): String = raw.ifBlank { LOCAL_NODE_ID }

internal fun JSONObject?.string(key: String): String = this?.opt(key) as? String ?: ""

internal fun JSONObject?.objects(key: String): List<JSONObject> =
    this?.optJSONArray(key)?.let { array -> (0 until array.length()).mapNotNull(array::optJSONObject) }
        .orEmpty()

internal fun JSONObject?.strings(key: String): List<String> =
    this?.optJSONArray(key)?.let { array ->
        (0 until array.length()).mapNotNull { array.opt(it) as? String }.filter { it.isNotBlank() }
    }.orEmpty()

internal fun JSONObject?.instant(key: String): Instant? {
    val value = string(key)
    if (value.isBlank() || value == "0001-01-01T00:00:00Z") return null
    return try {
        Instant.parse(value)
    } catch (_: DateTimeParseException) {
        null
    }
}
