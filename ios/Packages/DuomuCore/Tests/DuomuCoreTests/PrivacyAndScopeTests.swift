import XCTest
@testable import DuomuCore

final class PrivacyAndScopeTests: XCTestCase {
    func testLockscreenAccessoryHidesSensitiveTitlesWhenPrivacyEnabled() {
        let secretDecision = PendingDecision(
            id: "e42",
            summary: "机密生产库主备切换方案确认",
            task: "secret-db-cutover",
            check: false,
            options: ["立即切换", "推迟"],
            taskTitle: "核心支付库升级"
        )
        let dashboard = Dashboard(
            pending: [secretDecision],
            blocked: [BlockedPane(id: "p1", title: "内部会话")],
            tasks: [TaskItem(path: "tasks/a.md", title: "任务A", status: "work")],
            completed: [CompletedItem(path: "tasks/b.md", title: "完成B")]
        )

        let hiddenText = MailboxPrivacy.accessoryBodyText(dashboard: dashboard, privacyLockscreen: true)
        XCTAssertFalse(hiddenText.contains("机密生产库"))
        XCTAssertFalse(hiddenText.contains("核心支付库"))
        XCTAssertFalse(hiddenText.contains("secret-db-cutover"))
        XCTAssertTrue(hiddenText.contains("待回复 1"))
        XCTAssertTrue(hiddenText.contains("进行中 1"))
        XCTAssertTrue(hiddenText.contains("完成 1"))

        let visibleText = MailboxPrivacy.accessoryBodyText(dashboard: dashboard, privacyLockscreen: false)
        XCTAssertTrue(visibleText.contains("机密生产库主备切换方案确认"))
    }

    func testSharedDashboardSnapshotDefaultsPrivacyLockscreenTrueOnLegacyJSON() throws {
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .iso8601
        let encoded = try encoder.encode(SharedDashboardSnapshot(
            dashboard: Dashboard(),
            origin: "https://hub-a.example.com",
            deviceId: "dev-legacy",
            isDemoMode: false,
            privacyLockscreen: false,
            syncStatus: .synced
        ))
        var dict = try XCTUnwrap(JSONSerialization.jsonObject(with: encoded) as? [String: Any])
        dict.removeValue(forKey: "privacyLockscreen")
        dict.removeValue(forKey: "deviceId")
        let legacyData = try JSONSerialization.data(withJSONObject: dict)

        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        let decoded = try decoder.decode(SharedDashboardSnapshot.self, from: legacyData)
        XCTAssertTrue(decoded.privacyLockscreen)
        XCTAssertNil(decoded.deviceId)

        let tmpURL = FileManager.default.temporaryDirectory
            .appendingPathComponent("duomu-snap-\(UUID().uuidString).json")
        defer { try? FileManager.default.removeItem(at: tmpURL) }
        let store = SharedSnapshotStore(fileURL: tmpURL)
        store.save(SharedDashboardSnapshot(
            dashboard: Dashboard(),
            origin: "https://hub-a.example.com",
            deviceId: "dev-1",
            isDemoMode: false,
            privacyLockscreen: false,
            syncStatus: .synced
        ))
        let loaded = try XCTUnwrap(store.load())
        XCTAssertEqual(loaded.origin, "https://hub-a.example.com")
        XCTAssertEqual(loaded.deviceId, "dev-1")
        XCTAssertFalse(loaded.privacyLockscreen)
    }

    func testQuickAckScopeGuardRejectsCrossHubAndCrossDevice() {
        let hubA = HubCredentials(
            origin: "https://hub-a.example.com",
            deviceId: "dev-a",
            token: "tok-a-12345678",
            deviceName: "iPhone A"
        )
        let hubB = HubCredentials(
            origin: "https://hub-b.example.com",
            deviceId: "dev-b",
            token: "tok-b-12345678",
            deviceName: "iPhone B"
        )
        let demoSnap = SharedDashboardSnapshot(
            dashboard: Dashboard(),
            origin: DemoHubClient.demoOrigin,
            deviceId: DemoHubClient.demoCredentials.deviceId,
            isDemoMode: true,
            privacyLockscreen: true,
            syncStatus: .synced
        )

        // Exact Hub + deviceId matches.
        XCTAssertEqual(
            QuickAckScopeGuard.resolve(
                expectedOrigin: hubA.origin,
                expectedDeviceId: hubA.deviceId,
                activeCredentials: hubA,
                cachedSnapshot: nil
            ),
            .hub(hubA)
        )

        // Switched Hub with same decision ID must be rejected.
        XCTAssertEqual(
            QuickAckScopeGuard.resolve(
                expectedOrigin: hubA.origin,
                expectedDeviceId: hubA.deviceId,
                activeCredentials: hubB,
                cachedSnapshot: nil
            ),
            .rejected
        )

        // Re-paired on same Hub with a new deviceId must be rejected.
        let hubARepaired = HubCredentials(
            origin: hubA.origin,
            deviceId: "dev-a2",
            token: "tok-a2-12345678",
            deviceName: "iPhone A"
        )
        XCTAssertEqual(
            QuickAckScopeGuard.resolve(
                expectedOrigin: hubA.origin,
                expectedDeviceId: hubA.deviceId,
                activeCredentials: hubARepaired,
                cachedSnapshot: nil
            ),
            .rejected
        )

        // Missing scope metadata fails closed.
        XCTAssertEqual(
            QuickAckScopeGuard.resolve(
                expectedOrigin: "",
                expectedDeviceId: "",
                activeCredentials: hubA,
                cachedSnapshot: nil
            ),
            .rejected
        )
        XCTAssertEqual(
            QuickAckScopeGuard.resolve(
                expectedOrigin: hubA.origin,
                expectedDeviceId: "",
                activeCredentials: hubA,
                cachedSnapshot: nil
            ),
            .rejected
        )

        // Demo mode allowed when unpaired, rejected once paired to a real Hub.
        XCTAssertEqual(
            QuickAckScopeGuard.resolve(
                expectedOrigin: DemoHubClient.demoOrigin,
                expectedDeviceId: DemoHubClient.demoCredentials.deviceId,
                activeCredentials: nil,
                cachedSnapshot: demoSnap
            ),
            .demo(demoSnap)
        )
        XCTAssertEqual(
            QuickAckScopeGuard.resolve(
                expectedOrigin: DemoHubClient.demoOrigin,
                expectedDeviceId: DemoHubClient.demoCredentials.deviceId,
                activeCredentials: hubA,
                cachedSnapshot: demoSnap
            ),
            .rejected
        )
    }
}
