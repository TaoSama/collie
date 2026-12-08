import XCTest
@testable import DuomuCore

final class APNsSyncCoordinatorTests: XCTestCase {
    private actor RecordingTransport: HubTransportProtocol {
        enum Event: Equatable {
            case register(APNsRegistrationPayload)
            case unregister(String?)
        }

        private(set) var events: [Event] = []
        private(set) var maxConcurrentCalls: Int = 0
        private var currentConcurrentCalls: Int = 0
        private let delayNanoseconds: UInt64
        private let gateUnregister: Bool
        private var unregisterEnteredContinuation: CheckedContinuation<Void, Never>?
        private var unregisterReleaseContinuation: CheckedContinuation<Void, Never>?
        private var hasEnteredUnregister: Bool = false
        private var isUnregisterReleased: Bool = false

        init(delayNanoseconds: UInt64 = 0, gateUnregister: Bool = false) {
            self.delayNanoseconds = delayNanoseconds
            self.gateUnregister = gateUnregister
        }

        func waitUntilUnregisterEntered() async {
            if hasEnteredUnregister { return }
            await withCheckedContinuation { cont in
                unregisterEnteredContinuation = cont
            }
        }

        func releaseUnregister() {
            isUnregisterReleased = true
            unregisterReleaseContinuation?.resume()
            unregisterReleaseContinuation = nil
        }

        func pair(origin: String, code: String, deviceName: String) async throws -> HubCredentials {
            HubCredentials(origin: origin, deviceId: "dev-pair", token: "tok-pair-12345678", deviceName: deviceName)
        }
        func verifySession(_ credentials: HubCredentials) async throws {}
        func fetchDashboard(_ credentials: HubCredentials) async throws -> Dashboard { Dashboard() }
        func fetchDecisionDetail(_ credentials: HubCredentials, id: String) async throws -> [String: Any] { [:] }
        func fetchPending(_ credentials: HubCredentials) async throws -> [PendingDecision] { [] }
        func submitDecision(_ credentials: HubCredentials, id: String, choice: String?, reply: String?) async throws {}
        func revokeDevice(_ credentials: HubCredentials) async throws {}

        func registerAPNs(_ credentials: HubCredentials, payload: APNsRegistrationPayload) async throws {
            currentConcurrentCalls += 1
            maxConcurrentCalls = max(maxConcurrentCalls, currentConcurrentCalls)
            defer { currentConcurrentCalls -= 1 }
            if delayNanoseconds > 0 {
                try? await Task.sleep(nanoseconds: delayNanoseconds)
            }
            events.append(.register(payload))
        }

        func unregisterAPNs(_ credentials: HubCredentials, deviceToken: String?) async throws {
            currentConcurrentCalls += 1
            maxConcurrentCalls = max(maxConcurrentCalls, currentConcurrentCalls)
            defer { currentConcurrentCalls -= 1 }
            if gateUnregister {
                hasEnteredUnregister = true
                unregisterEnteredContinuation?.resume()
                unregisterEnteredContinuation = nil
                if !isUnregisterReleased {
                    await withCheckedContinuation { cont in
                        unregisterReleaseContinuation = cont
                    }
                }
            } else if delayNanoseconds > 0 {
                try? await Task.sleep(nanoseconds: delayNanoseconds)
            }
            events.append(.unregister(deviceToken))
        }

        func sendAPNsTest(_ credentials: HubCredentials, deviceToken: String?) async throws -> APNsTestResult {
            APNsTestResult(ok: true, detail: "ok")
        }
    }

    private let creds = HubCredentials(
        origin: "https://hub.example.com",
        deviceId: "dev-ios-1",
        token: "tok-test-12345678",
        deviceName: "iPhone"
    )

    func testDisablingLiveActivitySyncsPreferenceToHubEvenWithPushToStartToken() async {
        let transport = RecordingTransport()
        let coordinator = APNsSyncCoordinator(bundleId: "site.taoai.duomu", environment: .sandbox)
        await coordinator.activateSession(1)
        _ = await coordinator.updatePushToStartToken("aa11bb22cc33dd44")

        _ = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: true
        )
        _ = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: false, privacyLockscreen: true),
            force: true
        )

        let events = await transport.events
        XCTAssertEqual(events.count, 2)
        guard case .register(let second) = events[1] else {
            return XCTFail("Expected second event to be registerAPNs with liveActivityEnabled=false")
        }
        XCTAssertFalse(second.liveActivityEnabled)
        XCTAssertTrue(second.alertsEnabled)
        XCTAssertEqual(second.activityPushToStartToken, "aa11bb22cc33dd44")
    }

    func testDisablingAlertsWhileLiveActivityEnabledKeepsRegistration() async {
        let transport = RecordingTransport()
        let coordinator = APNsSyncCoordinator(bundleId: "site.taoai.duomu", environment: .sandbox)
        await coordinator.activateSession(1)
        _ = await coordinator.updateDeviceToken("1122334455667788")
        _ = await coordinator.updatePushToStartToken("9988776655443322")

        _ = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: false, liveActivityEnabled: true, privacyLockscreen: true),
            force: true
        )

        let events = await transport.events
        XCTAssertEqual(events.count, 1)
        guard case .register(let payload) = events[0] else {
            return XCTFail("Expected registerAPNs when alertsEnabled=false and liveActivityEnabled=true")
        }
        XCTAssertFalse(payload.alertsEnabled)
        XCTAssertTrue(payload.liveActivityEnabled)
    }

    func testDisablingBothAlertsAndLiveActivityUnregisters() async {
        let transport = RecordingTransport()
        let coordinator = APNsSyncCoordinator(bundleId: "site.taoai.duomu", environment: .sandbox)
        await coordinator.activateSession(1)
        _ = await coordinator.updateDeviceToken("1122334455667788")

        let state = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: false, liveActivityEnabled: false, privacyLockscreen: true),
            force: true
        )

        let events = await transport.events
        XCTAssertEqual(events, [.unregister("1122334455667788")])
        XCTAssertEqual(state.status, .idle)
    }

    func testConcurrentTokenUpdateToggleAndUnpairSerializeWithoutStaleOverwrite() async {
        let transport = RecordingTransport(delayNanoseconds: 30_000_000)
        let coordinator = APNsSyncCoordinator(bundleId: "site.taoai.duomu", environment: .sandbox)
        await coordinator.activateSession(1)
        _ = await coordinator.updateDeviceToken("deadbeef00001111")
        _ = await coordinator.updatePushToStartToken("cafebabe22223333")

        let creds = self.creds
        async let firstSync = coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: true
        )
        try? await Task.sleep(nanoseconds: 5_000_000)
        async let toggleOff = coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: false, privacyLockscreen: true),
            force: true
        )
        try? await Task.sleep(nanoseconds: 5_000_000)
        async let unpairCall = coordinator.unregisterAndEndSession(sessionID: 1, credentials: creds, transport: transport)

        _ = await (firstSync, toggleOff, unpairCall)

        let maxConcurrent = await transport.maxConcurrentCalls
        XCTAssertEqual(maxConcurrent, 1, "APNs register/unregister calls must be strictly serialized")

        let events = await transport.events
        XCTAssertEqual(events.last, .unregister("deadbeef00001111"), "Unpair must be the final operation on Hub")

        let finalState = await coordinator.currentState()
        XCTAssertEqual(finalState.status, .idle)
        XCTAssertNil(finalState.activityUpdateTokenHex)
    }

    /// P1-2 regression A: after an app restart where no prior update token exists in memory,
    /// confirming zero active Live Activities must send `clear_activity_update=true` to Hub,
    /// then reset the flag once acknowledged.
    func testMarkNoActiveActivityAfterRestartSendsClearActivityUpdateWithoutPriorLocalToken() async {
        let transport = RecordingTransport()
        let coordinator = APNsSyncCoordinator(bundleId: "site.taoai.duomu", environment: .sandbox)
        await coordinator.activateSession(1)
        _ = await coordinator.updatePushToStartToken("aabbccddeeff0011")

        // Cold restart: no local activityUpdateTokenHex was ever recorded in this process.
        await coordinator.markNoActiveLiveActivity()

        _ = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: false
        )
        _ = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: true
        )

        let events = await transport.events
        XCTAssertEqual(events.count, 2)
        guard case .register(let first) = events[0], case .register(let second) = events[1] else {
            return XCTFail("Expected two registerAPNs events")
        }
        XCTAssertTrue(first.clearActivityUpdate, "First sync after restart must clear stale Hub update token")
        XCTAssertNil(first.activityUpdateToken)
        XCTAssertFalse(second.clearActivityUpdate, "Flag should reset once Hub acknowledged clear")
    }

    /// P1-2 regression B: if terminal activity state arrives before any token callback,
    /// `clear_activity_update=true` must remain armed until the first token arrives and syncs.
    func testTerminalStateBeforeTokenArrivalKeepsClearArmedUntilTokenSyncs() async {
        let transport = RecordingTransport()
        let coordinator = APNsSyncCoordinator(bundleId: "site.taoai.duomu", environment: .sandbox)
        await coordinator.activateSession(1)

        await coordinator.markNoActiveLiveActivity()
        // First sync has no tokens yet -> must not drop the armed clear flag.
        _ = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: false
        )
        let beforeTokenEvents = await transport.events
        XCTAssertTrue(beforeTokenEvents.isEmpty)

        _ = await coordinator.updateDeviceToken("0011223344556677")
        _ = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: false
        )

        let events = await transport.events
        XCTAssertEqual(events.count, 1)
        guard case .register(let payload) = events[0] else {
            return XCTFail("Expected registerAPNs once device token arrived")
        }
        XCTAssertTrue(payload.clearActivityUpdate)
    }

    /// P1-3 regression: a late token callback captured for the old session while `unregisterAPNs`
    /// is suspended in flight must be rejected and never register the old session after unregister.
    func testLateOldSessionTokenCallbackDuringSuspendedUnregisterIsDropped() async {
        let transport = RecordingTransport(gateUnregister: true)
        let coordinator = APNsSyncCoordinator(bundleId: "site.taoai.duomu", environment: .sandbox)
        await coordinator.activateSession(1)
        _ = await coordinator.updateDeviceToken("1111222233334444")

        _ = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: true
        )

        let creds = self.creds
        let unpairTask = Task {
            await coordinator.unregisterAndEndSession(sessionID: 1, credentials: creds, transport: transport)
        }
        await transport.waitUntilUnregisterEntered()

        // Inject a late token callback captured for old session 1 while unregisterAPNs is suspended.
        _ = await coordinator.updatePushToStartToken("5555666677778888")
        let lateSyncTask = Task {
            await coordinator.sync(
                sessionID: 1,
                credentials: creds,
                transport: transport,
                preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
                force: true
            )
        }
        try? await Task.sleep(nanoseconds: 10_000_000)

        await transport.releaseUnregister()
        _ = await unpairTask.value
        let lateState = await lateSyncTask.value

        let events = await transport.events
        XCTAssertEqual(events.count, 2, "Late session-1 sync must be dropped; only initial register + unregister allowed")
        XCTAssertEqual(events.last, .unregister("1111222233334444"))
        XCTAssertEqual(lateState.status, .idle)
    }
}
