import XCTest
@testable import DuomuCore

final class PrivacyAndScopeTests: XCTestCase {
    private final class CredentialsBox: @unchecked Sendable {
        private let lock = NSLock()
        private var current: HubCredentials?

        init(_ initial: HubCredentials?) {
            self.current = initial
        }

        func get() -> HubCredentials? {
            lock.withLock { current }
        }

        func set(_ next: HubCredentials?) {
            lock.withLock { current = next }
        }
    }

    private actor GatedQuickAckTransport: HubTransportProtocol {
        private let dashboardToReturn: Dashboard
        private var fetchEnteredContinuation: CheckedContinuation<Void, Never>?
        private var fetchReleaseContinuation: CheckedContinuation<Void, Never>?
        private var hasEnteredFetch: Bool = false
        private var isReleased: Bool = false

        init(dashboardToReturn: Dashboard) {
            self.dashboardToReturn = dashboardToReturn
        }

        func waitUntilFetchDashboardEntered() async {
            if hasEnteredFetch { return }
            await withCheckedContinuation { cont in
                fetchEnteredContinuation = cont
            }
        }

        func releaseFetchDashboard() {
            isReleased = true
            fetchReleaseContinuation?.resume()
            fetchReleaseContinuation = nil
        }

        func pair(origin: String, code: String, deviceName: String) async throws -> HubCredentials {
            HubCredentials(origin: origin, deviceId: "d", token: "tok-12345678", deviceName: deviceName)
        }
        func verifySession(_ credentials: HubCredentials) async throws {}
        func fetchDecisionDetail(_ credentials: HubCredentials, id: String) async throws -> [String: Any] {
            ["id": id, "status": "open", "kind": "check", "options": []]
        }
        func fetchPending(_ credentials: HubCredentials) async throws -> [PendingDecision] {
            [PendingDecision(id: "e1", summary: "检查项", check: true, options: [])]
        }
        func submitDecision(_ credentials: HubCredentials, id: String, choice: String?, reply: String?) async throws {}
        func revokeDevice(_ credentials: HubCredentials) async throws {}
        func registerAPNs(_ credentials: HubCredentials, payload: APNsRegistrationPayload) async throws {}
        func unregisterAPNs(_ credentials: HubCredentials, deviceToken: String?) async throws {}
        func sendAPNsTest(_ credentials: HubCredentials, deviceToken: String?) async throws -> APNsTestResult {
            APNsTestResult(ok: true, detail: "ok")
        }

        func fetchDashboard(_ credentials: HubCredentials) async throws -> Dashboard {
            hasEnteredFetch = true
            fetchEnteredContinuation?.resume()
            fetchEnteredContinuation = nil
            if !isReleased {
                await withCheckedContinuation { cont in
                    fetchReleaseContinuation = cont
                }
            }
            return dashboardToReturn
        }
    }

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
        defer {
            try? FileManager.default.removeItem(at: tmpURL)
            try? FileManager.default.removeItem(at: tmpURL.appendingPathExtension("lock"))
        }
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

        XCTAssertEqual(
            QuickAckScopeGuard.resolve(
                expectedOrigin: hubA.origin,
                expectedDeviceId: hubA.deviceId,
                activeCredentials: hubA,
                cachedSnapshot: nil
            ),
            .hub(hubA)
        )
        XCTAssertEqual(
            QuickAckScopeGuard.resolve(
                expectedOrigin: hubA.origin,
                expectedDeviceId: hubA.deviceId,
                activeCredentials: hubB,
                cachedSnapshot: nil
            ),
            .rejected
        )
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

    /// P0 regression: toggling lock-screen privacy ON in Settings while a quick-ack intent is
    /// in flight must never be overwritten back to `false` when the quick-ack commits its snapshot.
    func testQuickAckPausedWhileEnablingLockscreenPrivacyNeverRestoresLeak() async throws {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("duomu-p0-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }

        let snapshotStore = SharedSnapshotStore(fileURL: dir.appendingPathComponent("snap.json"))
        let privacyStore = SharedPrivacyStore(fileURL: dir.appendingPathComponent("privacy.json"))
        privacyStore.saveLockscreenPrivacy(false)

        let hubA = HubCredentials(
            origin: "https://hub-a.example.com",
            deviceId: "dev-a",
            token: "tok-a-12345678",
            deviceName: "iPhone A"
        )
        let credsBox = CredentialsBox(hubA)
        let remainingSecret = PendingDecision(
            id: "e2",
            summary: "机密财务审批标题",
            task: "finance-cutover",
            check: false,
            options: ["批准", "拒绝"],
            taskTitle: "财务主库切换"
        )
        let transport = GatedQuickAckTransport(dashboardToReturn: Dashboard(pending: [remainingSecret]))
        let executor = QuickAckExecutor(
            snapshotStore: snapshotStore,
            readCurrentCredentials: { credsBox.get() },
            transport: transport
        )

        let task = Task {
            await executor.execute(decisionId: "e1", expectedOrigin: hubA.origin, expectedDeviceId: hubA.deviceId)
        }
        await transport.waitUntilFetchDashboardEntered()

        // User enables lock-screen privacy in Settings while quick-ack is awaiting Hub response.
        privacyStore.saveLockscreenPrivacy(true)

        await transport.releaseFetchDashboard()
        let committed = await task.value
        XCTAssertTrue(committed)

        // Authoritative privacy store remains true; widget renders count-only text with zero leakage.
        XCTAssertTrue(privacyStore.loadLockscreenPrivacy())
        let loaded = try XCTUnwrap(snapshotStore.load())
        let bodyText = MailboxPrivacy.accessoryBodyText(
            dashboard: loaded.dashboard,
            privacyLockscreen: privacyStore.loadLockscreenPrivacy()
        )
        XCTAssertFalse(bodyText.contains("机密财务审批标题"))
        XCTAssertFalse(bodyText.contains("财务主库切换"))
    }

    /// P1-1 regression A: switching from Hub A to Hub B while Hub A's quick-ack fetchDashboard
    /// is in flight must never overwrite Hub B's snapshot.
    func testQuickAckDelayedResponseAfterHubSwitchCannotOverwriteNewHubSnapshot() async throws {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("duomu-p1a-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }

        let snapshotStore = SharedSnapshotStore(fileURL: dir.appendingPathComponent("snap.json"))
        let hubA = HubCredentials(origin: "https://hub-a.example.com", deviceId: "dev-a", token: "tok-a-12345678", deviceName: "iPhone A")
        let hubB = HubCredentials(origin: "https://hub-b.example.com", deviceId: "dev-b", token: "tok-b-12345678", deviceName: "iPhone B")
        let credsBox = CredentialsBox(hubA)

        let hubADashboard = Dashboard(tasks: [TaskItem(path: "tasks/old-a.md", title: "Old Hub A Task", status: "work")])
        let hubBDashboard = Dashboard(tasks: [TaskItem(path: "tasks/new-b.md", title: "New Hub B Task", status: "work")])

        let transport = GatedQuickAckTransport(dashboardToReturn: hubADashboard)
        let executor = QuickAckExecutor(
            snapshotStore: snapshotStore,
            readCurrentCredentials: { credsBox.get() },
            transport: transport
        )

        let task = Task {
            await executor.execute(decisionId: "e1", expectedOrigin: hubA.origin, expectedDeviceId: hubA.deviceId)
        }
        await transport.waitUntilFetchDashboardEntered()

        // User unpairs Hub A and pairs Hub B before Hub A's dashboard response returns.
        credsBox.set(hubB)
        snapshotStore.save(SharedDashboardSnapshot(
            dashboard: hubBDashboard,
            origin: hubB.origin,
            deviceId: hubB.deviceId,
            isDemoMode: false,
            syncStatus: .synced
        ))

        await transport.releaseFetchDashboard()
        let committed = await task.value
        XCTAssertFalse(committed)

        let loaded = try XCTUnwrap(snapshotStore.load())
        XCTAssertEqual(loaded.origin, hubB.origin)
        XCTAssertEqual(loaded.deviceId, hubB.deviceId)
        XCTAssertEqual(loaded.dashboard.tasks.first?.title, "New Hub B Task")
    }

    /// P1-1 regression B: unpairing Hub A while its quick-ack fetchDashboard is in flight
    /// must never resurrect the deleted snapshot.
    func testQuickAckDelayedResponseAfterUnpairCannotResurrectClearedSnapshot() async throws {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("duomu-p1b-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }

        let snapshotStore = SharedSnapshotStore(fileURL: dir.appendingPathComponent("snap.json"))
        let hubA = HubCredentials(origin: "https://hub-a.example.com", deviceId: "dev-a", token: "tok-a-12345678", deviceName: "iPhone A")
        let credsBox = CredentialsBox(hubA)
        let hubADashboard = Dashboard(tasks: [TaskItem(path: "tasks/old-a.md", title: "Old Hub A Task", status: "work")])
        snapshotStore.save(SharedDashboardSnapshot(
            dashboard: hubADashboard,
            origin: hubA.origin,
            deviceId: hubA.deviceId,
            isDemoMode: false,
            syncStatus: .synced
        ))

        let transport = GatedQuickAckTransport(dashboardToReturn: hubADashboard)
        let executor = QuickAckExecutor(
            snapshotStore: snapshotStore,
            readCurrentCredentials: { credsBox.get() },
            transport: transport
        )

        let task = Task {
            await executor.execute(decisionId: "e1", expectedOrigin: hubA.origin, expectedDeviceId: hubA.deviceId)
        }
        await transport.waitUntilFetchDashboardEntered()

        // User unpairs Hub A and clears snapshot while Hub A's fetchDashboard is still in flight.
        credsBox.set(nil)
        snapshotStore.clear()

        await transport.releaseFetchDashboard()
        let committed = await task.value
        XCTAssertFalse(committed)
        XCTAssertNil(snapshotStore.load())
    }

    /// P0 regression (r3): if disk write fails (e.g. EFBIG errno=27 / ENOSPC) when enabling
    /// lock-screen privacy, the previously saved `false` file must already be invalidated so
    /// Widgets fail closed (`true`) and never keep showing sensitive titles.
    func testEnablingLockscreenPrivacyInvalidatesOldPublicFileEvenWhenWriteFails() throws {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("duomu-p0-diskfull-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }

        let privacyURL = dir.appendingPathComponent("shared-privacy.json")
        let normalStore = SharedPrivacyStore(fileURL: privacyURL)
        XCTAssertTrue(normalStore.saveLockscreenPrivacy(false))
        XCTAssertFalse(normalStore.loadLockscreenPrivacy())

        let failingStore = SharedPrivacyStore(fileURL: privacyURL) { _, _ in
            throw POSIXError(.EFBIG)
        }
        let saved = failingStore.saveLockscreenPrivacy(true)
        XCTAssertFalse(saved, "Write failure should be reported to caller for user feedback")
        XCTAssertTrue(failingStore.loadLockscreenPrivacy(), "Old `false` file must be invalidated so reads fail closed to `true`")

        let secret = PendingDecision(id: "e99", summary: "生产密钥轮换确认", task: "secret-rot", check: false, options: ["确认"])
        let body = MailboxPrivacy.accessoryBodyText(
            dashboard: Dashboard(pending: [secret]),
            privacyLockscreen: failingStore.loadLockscreenPrivacy()
        )
        XCTAssertFalse(body.contains("生产密钥轮换确认"))
    }

    func testDisablingLockscreenPrivacyWhenWriteFailsStaysHidden() throws {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("duomu-p0-disablefail-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }

        let privacyURL = dir.appendingPathComponent("shared-privacy.json")
        let failingStore = SharedPrivacyStore(fileURL: privacyURL) { _, _ in
            throw POSIXError(.ENOSPC)
        }
        XCTAssertFalse(failingStore.saveLockscreenPrivacy(false))
        XCTAssertTrue(failingStore.loadLockscreenPrivacy())
    }
}
