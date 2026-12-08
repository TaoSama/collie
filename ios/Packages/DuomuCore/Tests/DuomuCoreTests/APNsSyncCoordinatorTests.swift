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

        init(delayNanoseconds: UInt64 = 0) {
            self.delayNanoseconds = delayNanoseconds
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
            if delayNanoseconds > 0 {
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
        _ = await coordinator.updatePushToStartToken("aa11bb22cc33dd44")

        _ = await coordinator.sync(
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: true
        )
        _ = await coordinator.sync(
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
        _ = await coordinator.updateDeviceToken("1122334455667788")
        _ = await coordinator.updatePushToStartToken("9988776655443322")

        _ = await coordinator.sync(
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
        _ = await coordinator.updateDeviceToken("1122334455667788")

        let state = await coordinator.sync(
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
        _ = await coordinator.updateDeviceToken("deadbeef00001111")
        _ = await coordinator.updatePushToStartToken("cafebabe22223333")

        let creds = self.creds
        async let firstSync = coordinator.sync(
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: true
        )
        try? await Task.sleep(nanoseconds: 5_000_000)
        async let toggleOff = coordinator.sync(
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: false, privacyLockscreen: true),
            force: true
        )
        try? await Task.sleep(nanoseconds: 5_000_000)
        async let unpairCall = coordinator.unregisterAndReset(credentials: creds, transport: transport)

        _ = await (firstSync, toggleOff, unpairCall)

        let maxConcurrent = await transport.maxConcurrentCalls
        XCTAssertEqual(maxConcurrent, 1, "APNs register/unregister calls must be strictly serialized")

        let events = await transport.events
        XCTAssertEqual(events.last, .unregister("deadbeef00001111"), "Unpair must be the final operation on Hub")

        let finalState = await coordinator.currentState()
        XCTAssertEqual(finalState.status, .idle)
        XCTAssertNil(finalState.activityUpdateTokenHex)
    }
}
