package io.github.taosama.collie.data

import io.github.taosama.collie.notification.summarizeTaskGroups
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Test
import java.time.Instant
import java.time.ZoneOffset

class TaskSortTest {
    private val now = Instant.parse("2026-12-08T12:00:00Z")

    @Test
    fun activeTasksSortByRealWaitingThenCreatedAtDescThenPathAsc() {
        val memory = JSONObject(
            """
            {
              "files": [
                {"name": "tasks/legacy-b.md", "text": "# legacy-b\n- 11:00 已问人"},
                {"name": "tasks/legacy-a.md", "text": "# legacy-a\n- 11:00 合 main 待发版"},
                {"name": "tasks/work-old.md", "text": "# work-old\n- w-work"},
                {"name": "tasks/idle-new.md", "text": "# idle-new\n- w-idle"},
                {"name": "tasks/wait-real.md", "text": "# wait-real\n- w-wait"}
              ],
              "followup": {
                "tasks/work-old.md": {"status": "active", "created_at": "2026-12-08T09:00:00Z", "last_progress_at": "2026-12-08T11:55:00Z"},
                "tasks/idle-new.md": {"status": "active", "created_at": "2026-12-08T11:00:00Z"},
                "tasks/wait-real.md": {"status": "waiting", "decision": "e9", "created_at": "2026-12-08T08:00:00Z"}
              }
            }
            """.trimIndent(),
        )
        val superView = JSONObject(
            """
            {
              "pending": [{"id": "e9", "task": "w-wait", "check": true}],
              "workers": [
                {"name": "w-work", "status": "working", "created_at": "2026-12-08T09:00:00Z"},
                {"name": "w-idle", "status": "idle", "created_at": "2026-12-08T11:00:00Z"}
              ]
            }
            """.trimIndent(),
        )
        val dashboard = SnapshotParts(
            memory = memory,
            superView = superView,
            pendingFetchedAt = now,
            tasksFetchedAt = now,
        ).project(now)

        assertEquals(
            listOf(
                "tasks/wait-real.md",
                "tasks/idle-new.md",
                "tasks/work-old.md",
                "tasks/legacy-a.md",
                "tasks/legacy-b.md",
            ),
            dashboard.tasks.map { it.path },
        )

        val summary = summarizeTaskGroups(dashboard.tasks)
        assertEquals(
            listOf("idle-new", "work-old", "wait-real"),
            summary.recent.map { it.title },
        )
    }

    @Test
    fun completedTasksBreakTimestampTiesByPathAscending() {
        val completed = JSONObject(
            """
            {
              "tasks": [
                {"path": "tasks/done/b.md", "title": "B", "at": "2026-12-08T10:00:00Z"},
                {"path": "tasks/done/a.md", "title": "A", "at": "2026-12-08T10:00:00Z"},
                {"path": "tasks/done/c.md", "title": "C", "at": "2026-12-08T11:00:00Z"}
              ]
            }
            """.trimIndent(),
        )
        val result = SnapshotParts(completed = completed).project(now, ZoneOffset.UTC)
        assertEquals(
            listOf("tasks/done/c.md", "tasks/done/a.md", "tasks/done/b.md"),
            result.completed.map { it.path },
        )
    }

    @Test
    fun completedTasksIncludeUnarchivedClosingPathAndTransitionCleanlyToArchive() {
        val beforeArchive = JSONObject(
            """
            {
              "tasks": [
                {"path": "tasks/done/archived.md", "title": "Archived", "at": "2026-12-08T10:00:00Z"},
                {"path": "tasks/just-closed.md", "title": "Just closed", "at": "2026-12-08T11:30:00Z"}
              ]
            }
            """.trimIndent(),
        )
        val pendingResult = SnapshotParts(completed = beforeArchive).project(now, ZoneOffset.UTC)
        assertEquals(
            listOf("tasks/just-closed.md", "tasks/done/archived.md"),
            pendingResult.completed.map { it.path },
        )

        val afterArchive = JSONObject(
            """
            {
              "tasks": [
                {"path": "tasks/done/archived.md", "title": "Archived", "at": "2026-12-08T10:00:00Z"},
                {"path": "tasks/done/just-closed.md", "title": "Just closed", "at": "2026-12-08T11:30:00Z"}
              ]
            }
            """.trimIndent(),
        )
        val archivedResult = SnapshotParts(completed = afterArchive).project(now, ZoneOffset.UTC)
        assertEquals(
            listOf("tasks/done/just-closed.md", "tasks/done/archived.md"),
            archivedResult.completed.map { it.path },
        )
    }

    @Test
    fun legacyTaskSummaryOrderDoesNotJumpWhenModOrUpdatedAtChanges() {
        fun projectWithMods(modA: String, modZ: String) = SnapshotParts(
            memory = JSONObject(
                """
                {
                  "files": [
                    {"name": "tasks/z.md", "text": "# Z", "mod": "$modZ"},
                    {"name": "tasks/a.md", "text": "# A", "mod": "$modA"}
                  ]
                }
                """.trimIndent(),
            ),
        ).project(now)

        val first = projectWithMods("2026-12-08T08:00:00Z", "2026-12-08T11:00:00Z")
        val second = projectWithMods("2026-12-08T11:00:00Z", "2026-12-08T08:00:00Z")
        assertEquals(listOf("tasks/a.md", "tasks/z.md"), first.tasks.map { it.path })
        assertEquals(listOf("tasks/a.md", "tasks/z.md"), second.tasks.map { it.path })

        val summaryFirst = summarizeTaskGroups(first.tasks)
        val summarySecond = summarizeTaskGroups(second.tasks)
        assertEquals(listOf("A", "Z"), summaryFirst.recent.map { it.title })
        assertEquals(listOf("A", "Z"), summarySecond.recent.map { it.title })
        assertEquals(Instant.parse("2026-12-08T08:00:00Z"), summaryFirst.recent[0].updatedAt)
        assertEquals(Instant.parse("2026-12-08T11:00:00Z"), summarySecond.recent[0].updatedAt)
    }

    @Test
    fun decisionFreshnessMatchesWebOnAddResolveAndBlockedWorker() {
        val memory = JSONObject(
            """
            {
              "files": [
                {"name": "tasks/a.md", "text": "# A\n- w-a"},
                {"name": "tasks/z.md", "text": "# Z"},
                {"name": "tasks/m.md", "text": "# M"}
              ],
              "followup": {
                "tasks/a.md": {"status": "waiting", "decision": "e1", "worker": "w-a", "worker_created": "2026-12-08T09:00:00Z", "created_at": "2026-12-08T09:00:00Z"},
                "tasks/z.md": {"status": "active", "created_at": "2026-12-08T10:00:00Z"},
                "tasks/m.md": {"status": "active"}
              }
            }
            """.trimIndent(),
        )
        fun superWith(pendingJson: String, workerStatus: String, quietAsk: Boolean = false) = JSONObject(
            """
            {
              "pending": $pendingJson,
              "workers": [
                {"name": "w-a", "status": "$workerStatus", "quiet_ask": $quietAsk, "created_at": "2026-12-08T09:00:00Z", "ended": false}
              ]
            }
            """.trimIndent(),
        )

        val t1 = Instant.parse("2026-12-08T11:00:01Z")
        val t2 = Instant.parse("2026-12-08T11:00:02Z")
        val t3 = Instant.parse("2026-12-08T11:00:03Z")

        // Decision added before super catches up (tasksFetchedAt > pendingFetchedAt): pinned.
        val added = SnapshotParts(
            superView = superWith("[]", "idle"),
            memory = memory,
            pendingFetchedAt = t1,
            tasksFetchedAt = t2,
        ).project(now)
        assertEquals(listOf("tasks/a.md", "tasks/z.md", "tasks/m.md"), added.tasks.map { it.path })

        // Decision resolved in newer super frame before task snapshot updates: reverts immediately.
        val resolved = SnapshotParts(
            superView = superWith("[]", "idle"),
            memory = memory,
            pendingFetchedAt = t3,
            tasksFetchedAt = t2,
        ).project(now)
        assertEquals(listOf("tasks/z.md", "tasks/a.md", "tasks/m.md"), resolved.tasks.map { it.path })

        // Active non-quiet blocked worker still keeps task pinned after decision cleared.
        val blocked = SnapshotParts(
            superView = superWith("[]", "blocked", quietAsk = false),
            memory = memory,
            pendingFetchedAt = t3,
            tasksFetchedAt = t2,
        ).project(now)
        assertEquals(listOf("tasks/a.md", "tasks/z.md", "tasks/m.md"), blocked.tasks.map { it.path })

        // Quiet blocked worker does not keep task pinned after decision cleared.
        val quiet = SnapshotParts(
            superView = superWith("[]", "blocked", quietAsk = true),
            memory = memory,
            pendingFetchedAt = t3,
            tasksFetchedAt = t2,
        ).project(now)
        assertEquals(listOf("tasks/z.md", "tasks/a.md", "tasks/m.md"), quiet.tasks.map { it.path })
    }

    @Test
    fun fresherSuperWorkingOverridesStaleBlockedStateWithoutMisreportingWaitOrPinning() {
        val memory = JSONObject(
            """
            {
              "files": [
                {"name": "tasks/old-work.md", "text": "# Old Work\n- w-run"},
                {"name": "tasks/newer-idle.md", "text": "# Newer Idle"}
              ],
              "followup": {
                "tasks/old-work.md": {"status": "active", "worker": "w-run", "worker_created": "2026-12-08T09:00:00Z", "created_at": "2026-12-08T09:00:00Z"},
                "tasks/newer-idle.md": {"status": "active", "created_at": "2026-12-08T10:00:00Z"}
              }
            }
            """.trimIndent(),
        )
        val staleBlockedState = JSONObject(
            """
            {
              "ok": true,
              "agents": [
                {"pane_id": "p:1", "name": "w-run", "status": "blocked", "quiet_ask": false, "machine": ""}
              ]
            }
            """.trimIndent(),
        )
        val freshWorkingSuper = JSONObject(
            """
            {
              "pending": [],
              "workers": [
                {"name": "w-run", "pane_id": "p:1", "status": "working", "quiet_ask": false, "created_at": "2026-12-08T09:00:00Z", "ended": false}
              ]
            }
            """.trimIndent(),
        )
        val t1 = Instant.parse("2026-12-08T11:00:01Z")
        val t2 = Instant.parse("2026-12-08T11:00:02Z")
        val t3 = Instant.parse("2026-12-08T11:00:03Z")

        // New super (t2) + stale state (t1): worker is running, not wait, not pinned, 0 blocked.
        val superNewer = SnapshotParts(
            memory = memory,
            superView = freshWorkingSuper,
            state = staleBlockedState,
            pendingFetchedAt = t2,
            stateFetchedAt = t1,
            tasksFetchedAt = t2,
        ).project(now)
        assertEquals(listOf("tasks/newer-idle.md", "tasks/old-work.md"), superNewer.tasks.map { it.path })
        assertEquals("work", superNewer.tasks.first { it.path == "tasks/old-work.md" }.status)
        assertEquals(t2, superNewer.tasks.first { it.path == "tasks/old-work.md" }.statusFetchedAt)
        assertEquals(emptyList<String>(), superNewer.blocked.map { it.id })
        assertEquals(0, superNewer.statusCounts().awaitingReply)

        // Failed state falling back to stale lastGoodState (t1) with newer super (t2): same result.
        val failedState = SnapshotParts(
            memory = memory,
            superView = freshWorkingSuper,
            state = JSONObject("""{"ok": false, "agents": []}"""),
            lastGoodState = staleBlockedState,
            pendingFetchedAt = t2,
            stateFetchedAt = t1,
            tasksFetchedAt = t2,
        ).project(now)
        assertEquals(listOf("tasks/newer-idle.md", "tasks/old-work.md"), failedState.tasks.map { it.path })
        assertEquals("work", failedState.tasks.first { it.path == "tasks/old-work.md" }.status)
        assertEquals(emptyList<String>(), failedState.blocked.map { it.id })

        // New state (t3) reporting blocked overrides older super (t2) reporting working: wait & pinned.
        val stateNewerBlocked = SnapshotParts(
            memory = memory,
            superView = freshWorkingSuper,
            state = staleBlockedState,
            pendingFetchedAt = t2,
            stateFetchedAt = t3,
            tasksFetchedAt = t2,
        ).project(now)
        assertEquals(listOf("tasks/old-work.md", "tasks/newer-idle.md"), stateNewerBlocked.tasks.map { it.path })
        assertEquals("wait", stateNewerBlocked.tasks.first { it.path == "tasks/old-work.md" }.status)
        assertEquals(listOf("p:1"), stateNewerBlocked.blocked.map { it.id })

        // New state (t3) reporting working overrides older super (t2) reporting blocked: work & unpinned.
        val staleBlockedSuper = JSONObject(
            """
            {
              "pending": [],
              "workers": [
                {"name": "w-run", "pane_id": "p:1", "status": "blocked", "quiet_ask": false, "created_at": "2026-12-08T09:00:00Z", "ended": false}
              ]
            }
            """.trimIndent(),
        )
        val freshWorkingState = JSONObject(
            """
            {
              "ok": true,
              "agents": [
                {"pane_id": "p:1", "name": "w-run", "status": "working", "quiet_ask": false, "machine": ""}
              ]
            }
            """.trimIndent(),
        )
        val stateNewerWorking = SnapshotParts(
            memory = memory,
            superView = staleBlockedSuper,
            state = freshWorkingState,
            pendingFetchedAt = t2,
            stateFetchedAt = t3,
            tasksFetchedAt = t2,
        ).project(now)
        assertEquals(listOf("tasks/newer-idle.md", "tasks/old-work.md"), stateNewerWorking.tasks.map { it.path })
        assertEquals("work", stateNewerWorking.tasks.first { it.path == "tasks/old-work.md" }.status)
        assertEquals(emptyList<String>(), stateNewerWorking.blocked.map { it.id })
    }
}
