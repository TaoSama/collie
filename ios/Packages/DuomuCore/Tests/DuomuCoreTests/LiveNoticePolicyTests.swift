import XCTest
@testable import DuomuCore

final class LiveNoticePolicyTests: XCTestCase {
    func testPriorityDecisionOverSessionOverAnomalyOverRunning() {
        let now = Date()
        let dashboard = Dashboard(
            pending: [PendingDecision(id: "e101", summary: "发布审批", check: true, at: now)],
            blocked: [BlockedPane(id: "pane-1", title: "build", summary: "Confirm?", at: now, statusFetchedAt: now)],
            tasks: [TaskItem(path: "tasks/a.md", title: "Task A", status: "stalled", updatedAt: now, projects: [ProjectItem(id: "p1", name: "duomu")], statusFetchedAt: now)],
            openTaskCount: 1,
            pendingFetchedAt: now,
            stateFetchedAt: now,
            tasksFetchedAt: now
        )

        let plan1 = LiveNoticePolicy.plan(dashboard: dashboard, liveEnabled: true, liveRunningEnabled: true, now: now)
        XCTAssertEqual(plan1.primary?.kind, .decision)
        XCTAssertEqual(plan1.primary?.freshUntil.timeIntervalSince(now) ?? 0, noticeFreshnessSeconds, accuracy: 0.5)

        var noDecision = dashboard
        noDecision.pending = []
        let plan2 = LiveNoticePolicy.plan(dashboard: noDecision, liveEnabled: true, liveRunningEnabled: true, now: now)
        XCTAssertEqual(plan2.primary?.kind, .session)

        var noSession = noDecision
        noSession.blocked = []
        let plan3 = LiveNoticePolicy.plan(dashboard: noSession, liveEnabled: true, liveRunningEnabled: true, now: now)
        XCTAssertEqual(plan3.primary?.kind, .anomaly)
    }

    func testStaleNoticeDropsAfterSevenMinutes() {
        let fetchedAt = Date(timeIntervalSince1970: 1_700_000_000)
        let afterWindow = fetchedAt.addingTimeInterval(noticeFreshnessSeconds + 1)
        let dashboard = Dashboard(
            pending: [PendingDecision(id: "e201", summary: "已过期", check: true, at: fetchedAt)],
            pendingFetchedAt: fetchedAt
        )
        let plan = LiveNoticePolicy.plan(dashboard: dashboard, liveEnabled: true, liveRunningEnabled: true, now: afterWindow)
        XCTAssertNil(plan.primary)
    }

    func testAPNsPayloadSnakeCaseEncoding() throws {
        let payload = APNsRegistrationPayload(
            deviceToken: "aabbcc",
            activityPushToStartToken: "ddeeff",
            activityUpdateToken: "112233",
            activityId: "act-01",
            environment: .production,
            bundleId: "site.taoai.duomu",
            privacyLockscreen: true,
            liveActivityEnabled: true,
            alertsEnabled: true,
            clearActivityUpdate: false
        )
        let data = try JSONEncoder().encode(payload)
        let obj = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
        XCTAssertEqual(obj["device_token"] as? String, "aabbcc")
        XCTAssertEqual(obj["activity_push_to_start_token"] as? String, "ddeeff")
        XCTAssertEqual(obj["activity_update_token"] as? String, "112233")
        XCTAssertEqual(obj["activity_id"] as? String, "act-01")
        XCTAssertEqual(obj["environment"] as? String, "production")
        XCTAssertEqual(obj["bundle_id"] as? String, "site.taoai.duomu")
        XCTAssertEqual(obj["privacy_lockscreen"] as? Bool, true)
        XCTAssertEqual(obj["live_activity_enabled"] as? Bool, true)
        XCTAssertEqual(obj["alerts_enabled"] as? Bool, true)
    }

    func testRemoteLiveStateDecodingMatchesHubAPNsContract() throws {
        let remoteJSON = """
        {
          "kind": "decision",
          "title": "release-check",
          "summary": "等待确认",
          "route": "#/d/e42",
          "decisions": 2,
          "sessions": 1,
          "anomalies": 0,
          "running": 3,
          "progress_completed": 4,
          "progress_total": 6,
          "updated_at": 1765190000,
          "privacy": false
        }
        """.data(using: .utf8)!
        let decoded = try JSONDecoder().decode(DuomuLiveContentState.self, from: remoteJSON)
        XCTAssertEqual(decoded.kind, "decision")
        XCTAssertEqual(decoded.title, "release-check")
        XCTAssertEqual(decoded.route, "#/d/e42")
        XCTAssertEqual(decoded.decisions, 2)
        XCTAssertEqual(decoded.sessions, 1)
        XCTAssertEqual(decoded.running, 3)
        XCTAssertEqual(decoded.progressCompleted, 4)
        XCTAssertEqual(decoded.progressTotal, 6)
        XCTAssertEqual(decoded.updatedAt, 1765190000)
        XCTAssertFalse(decoded.privacy)
    }
}
