import XCTest
@testable import DuomuCore

final class APNsSyncCoordinatorTests: XCTestCase {
    private actor RecordingTransport: HubTransportProtocol {
        enum Event: Equatable {
            case register(APNsRegistrationPayload)
            case unregister(String?)
        }

        private(set) var events: [Event] = []
        private(set) var registeredOrigins: [String] = []
        private(set) var unregisteredOrigins: [String] = []
        private(set) var maxConcurrentCalls: Int = 0
        private var currentConcurrentCalls: Int = 0
        private let delayNanoseconds: UInt64
        private let gateUnregister: Bool
        private let rejectTokenlessClearWith400: Bool
        private var remainingUnregisterFailures: Int
        private let unregisterFailureError: HubClientError
        private var unregisterEnteredContinuation: CheckedContinuation<Void, Never>?
        private var unregisterReleaseContinuation: CheckedContinuation<Void, Never>?
        private var hasEnteredUnregister: Bool = false
        private var isUnregisterReleased: Bool = false

        init(
            delayNanoseconds: UInt64 = 0,
            gateUnregister: Bool = false,
            rejectTokenlessClearWith400: Bool = false,
            failUnregisterAttempts: Int = 0,
            unregisterFailureError: HubClientError = .network("simulated unregister outage")
        ) {
            self.delayNanoseconds = delayNanoseconds
            self.gateUnregister = gateUnregister
            self.rejectTokenlessClearWith400 = rejectTokenlessClearWith400
            self.remainingUnregisterFailures = failUnregisterAttempts
            self.unregisterFailureError = unregisterFailureError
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
            registeredOrigins.append(credentials.origin)
            if rejectTokenlessClearWith400 && !payload.hasAnyToken && payload.clearActivityUpdate {
                throw HubClientError.httpStatus(400)
            }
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
            unregisteredOrigins.append(credentials.origin)
            if remainingUnregisterFailures > 0 {
                remainingUnregisterFailures -= 1
                throw unregisterFailureError
            }
        }

        func sendAPNsTest(_ credentials: HubCredentials, deviceToken: String?) async throws -> APNsTestResult {
            APNsTestResult(ok: true, detail: "ok")
        }

        func cancelAutoPick(_ credentials: HubCredentials, id: String) async throws {}
        func fetchAutoPickReceipts(_ credentials: HubCredentials, after cursor: Int?) async throws -> AutoPickReceiptPage? {
            AutoPickReceiptPage()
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

    /// P1-2 (r2) regression: after an app restart with push-to-start token present,
    /// confirming zero active Live Activities sends `clear_activity_update=true` once and resets.
    func testMarkNoActiveActivityAfterRestartSendsClearActivityUpdateWithoutPriorLocalToken() async {
        let transport = RecordingTransport()
        let coordinator = APNsSyncCoordinator(bundleId: "site.taoai.duomu", environment: .sandbox)
        await coordinator.activateSession(1)
        _ = await coordinator.updatePushToStartToken("aabbccddeeff0011")

        await coordinator.markNoActiveLiveActivity(forSessionID: 1)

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

    /// P1-1 (r3) regression A: cold start with ZERO local tokens ever delivered still sends
    /// `clear_activity_update=true` using the authenticated paired device session.
    func testColdStartWithZeroLocalTokensSendsClearActivityUpdateViaAuthenticatedSession() async {
        let transport = RecordingTransport()
        let coordinator = APNsSyncCoordinator(bundleId: "site.taoai.duomu", environment: .sandbox)
        await coordinator.activateSession(1)

        // No deviceToken, no pushToStartToken, no activityUpdateToken in this process.
        await coordinator.markNoActiveLiveActivity(forSessionID: 1)
        _ = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: false, liveActivityEnabled: true, privacyLockscreen: true),
            force: false
        )

        let events = await transport.events
        XCTAssertEqual(events.count, 1)
        guard case .register(let payload) = events[0] else {
            return XCTFail("Expected tokenless registerAPNs with clear_activity_update=true")
        }
        XCTAssertTrue(payload.clearActivityUpdate)
        XCTAssertFalse(payload.hasAnyToken)
    }

    /// P1-1 (r3) regression B: when Hub returns HTTP 400 because the cleared stale update token
    /// was the only remaining token on Hub, coordinator falls back to `/api/push/apns/unregister`
    /// so no stale update token remains registered.
    func testColdStartTokenlessClearFallsBackToUnregisterOnHub400() async {
        let transport = RecordingTransport(rejectTokenlessClearWith400: true)
        let coordinator = APNsSyncCoordinator(bundleId: "site.taoai.duomu", environment: .sandbox)
        await coordinator.activateSession(1)

        await coordinator.markNoActiveLiveActivity(forSessionID: 1)
        let state = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: false, liveActivityEnabled: true, privacyLockscreen: true),
            force: false
        )

        let events = await transport.events
        XCTAssertEqual(events.count, 2)
        guard case .register(let attempt) = events[0] else {
            return XCTFail("Expected initial tokenless clear attempt")
        }
        XCTAssertTrue(attempt.clearActivityUpdate)
        XCTAssertEqual(events[1], .unregister(nil), "Must fall back to unregister when Hub rejects empty token set")
        XCTAssertEqual(state.status, .idle)
    }

    /// P2-1 (r3) regression: repeated idle `markNoActiveLiveActivity` calls in the same session
    /// after clear has been acknowledged must NOT re-arm `clear_activity_update=true` and reset Hub backoff,
    /// until a real Live Activity runs and subsequently ends.
    func testRepeatedNoActiveActivityConfirmationInSameSessionDoesNotResendClearActivityUpdate() async {
        let transport = RecordingTransport()
        let coordinator = APNsSyncCoordinator(bundleId: "site.taoai.duomu", environment: .sandbox)
        await coordinator.activateSession(1)
        _ = await coordinator.updateDeviceToken("0011223344556677")

        // 1. Initial launch confirmation sends clear_activity_update=true.
        await coordinator.markNoActiveLiveActivity(forSessionID: 1)
        _ = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: false
        )

        // 2. Normal forced sync records clear_activity_update=false.
        _ = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: true
        )

        // 3. Repeated idle foreground poll calls markNoActiveLiveActivity again -> must NOT resend clear=true!
        await coordinator.markNoActiveLiveActivity(forSessionID: 1)
        _ = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: false
        )

        let eventsAfterIdlePoll = await transport.events
        XCTAssertEqual(eventsAfterIdlePoll.count, 2, "Repeated idle confirmation must not emit extra registerAPNs")

        // 4. A new Live Activity starts, reports update token, and later ends -> clear_activity_update=true IS sent again.
        _ = await coordinator.updateActivityUpdateToken("feedface12345678", activityId: "act-2")
        _ = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: false
        )
        await coordinator.markNoActiveLiveActivity(forSessionID: 1)
        _ = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: false
        )

        let allEvents = await transport.events
        XCTAssertEqual(allEvents.count, 4)
        guard case .register(let finalClear) = allEvents[3] else {
            return XCTFail("Expected clear_activity_update=true after real activity ended")
        }
        XCTAssertTrue(finalClear.clearActivityUpdate)
    }

    /// P1-3 (r2) regression: a late token callback captured for the old session while `unregisterAPNs`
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

    /// P1-2 (r3) regression: while Hub A's unpair `revokeDevice` is suspended in flight,
    /// user pairs Hub B and starts Hub B's Live Activity; when Hub A's revoke resumes and finishes,
    /// Hub B's Live Activity, session generation, and APNs registration must remain completely untouched.
    func testDelayedOldHubUnpairRevokeNeverEndsNewlyPairedHubLiveActivity() async {
        actor LiveActivityRegistry {
            var activeIDs: Set<String> = ["act-hub-a"]
            var endedBatches: [Set<String>] = []

            func end(ids: Set<String>) {
                endedBatches.append(ids)
                activeIDs.subtract(ids)
            }

            func start(_ id: String) {
                activeIDs.insert(id)
            }
        }

        actor SessionGenBox {
            var value: Int = 2
            func set(_ v: Int) { value = v }
        }

        actor RevokeGate {
            private var entered = false
            private var released = false
            private var enterCont: CheckedContinuation<Void, Never>?
            private var releaseCont: CheckedContinuation<Void, Never>?

            func enterAndWait() async {
                entered = true
                enterCont?.resume()
                enterCont = nil
                if !released {
                    await withCheckedContinuation { cont in
                        releaseCont = cont
                    }
                }
            }

            func waitUntilEntered() async {
                if entered { return }
                await withCheckedContinuation { cont in
                    enterCont = cont
                }
            }

            func release() {
                released = true
                releaseCont?.resume()
                releaseCont = nil
            }
        }

        let hubA = HubCredentials(origin: "https://hub-a.example.com", deviceId: "dev-a", token: "tok-a-12345678", deviceName: "iPhone")
        let hubB = HubCredentials(origin: "https://hub-b.example.com", deviceId: "dev-b", token: "tok-b-12345678", deviceName: "iPhone")
        let transport = RecordingTransport()
        let coordinator = APNsSyncCoordinator(bundleId: "site.taoai.duomu", environment: .sandbox)
        let registry = LiveActivityRegistry()
        let genBox = SessionGenBox()
        let revokeGate = RevokeGate()

        await coordinator.activateSession(1)
        _ = await coordinator.updateDeviceToken("aaaa1111bbbb2222")

        let plan = ScopedUnpairPlan(
            oldSessionID: 1,
            unpairGeneration: 2,
            oldCredentials: hubA,
            wasDemoMode: false,
            oldActivityIDs: ["act-hub-a"]
        )

        let unpairTask = Task {
            await plan.executeAsyncCleanup(
                endScopedActivities: { ids in
                    await registry.end(ids: ids)
                },
                unregisterAPNs: { sid, creds in
                    _ = await coordinator.unregisterAndEndSession(sessionID: sid, credentials: creds, transport: transport)
                },
                revokeDevice: { _ in
                    await revokeGate.enterAndWait()
                },
                currentGeneration: {
                    await genBox.value
                }
            )
        }

        // Wait until Hub A's revokeDevice network request is suspended in flight.
        await revokeGate.waitUntilEntered()

        // While Hub A revoke is hanging, user pairs Hub B (session 3) and starts Hub B's Live Activity.
        await genBox.set(3)
        await coordinator.activateSession(3)
        await registry.start("act-hub-b")
        _ = await coordinator.updateActivityUpdateToken("bbbb3333cccc4444", activityId: "act-hub-b")
        _ = await coordinator.sync(
            sessionID: 3,
            credentials: hubB,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: true
        )

        // Now Hub A's revokeDevice finishes.
        await revokeGate.release()
        let stillUnpaired = await unpairTask.value

        XCTAssertFalse(stillUnpaired, "Old unpair must recognize generation advanced to Hub B and suppress stale UI")
        let remainingActivities = await registry.activeIDs
        XCTAssertEqual(remainingActivities, ["act-hub-b"], "Hub A unpair must end act-hub-a only and leave act-hub-b alive")

        let finalAPNsState = await coordinator.currentState()
        XCTAssertEqual(finalAPNsState.activeActivityId, "act-hub-b")
        XCTAssertEqual(finalAPNsState.activityUpdateTokenHex, "bbbb3333cccc4444")
    }

    /// P1-1 (r4) regression: when Hub returns HTTP 400 to a tokenless `clear_activity_update=true`
    /// and the fallback `unregisterAPNs(..., deviceToken: nil)` fails, the coordinator must NOT swallow
    /// the error or record cleanup as complete; it must surface `.failed(...)` and retry on the next
    /// zero-token sync until unregister succeeds, then deduplicate subsequent idle confirmations.
    func testColdStart400FallbackUnregisterFailurePreservesClearFlagAndRetriesOnNextSync() async {
        let transport = RecordingTransport(
            rejectTokenlessClearWith400: true,
            failUnregisterAttempts: 1,
            unregisterFailureError: .httpStatus(503)
        )
        let coordinator = APNsSyncCoordinator(bundleId: "site.taoai.duomu", environment: .sandbox)
        await coordinator.activateSession(1)

        await coordinator.markNoActiveLiveActivity(forSessionID: 1)

        // 1. First sync: register(clear=true) -> 400 -> fallback unregister fails with 503.
        let firstState = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: false, liveActivityEnabled: true, privacyLockscreen: true),
            force: false
        )
        if case .failed(let msg) = firstState.status {
            XCTAssertTrue(msg.contains("503"), "Expected failed status to expose fallback unregister error, got: \(msg)")
        } else {
            XCTFail("Expected `.failed` status when 400 fallback unregister fails, got \(firstState.status)")
        }

        // 2. Second zero-token sync (force: false, without re-calling markNoActiveLiveActivity):
        // must retry because cleanup was NOT marked completed on the failed attempt.
        let secondState = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: false, liveActivityEnabled: true, privacyLockscreen: true),
            force: false
        )
        XCTAssertEqual(secondState.status, .idle)

        let eventsAfterRetry = await transport.events
        XCTAssertEqual(eventsAfterRetry.count, 4, "Must retry both register(clear=true) and fallback unregister after failure")
        XCTAssertEqual(eventsAfterRetry[1], .unregister(nil))
        XCTAssertEqual(eventsAfterRetry[3], .unregister(nil))

        // 3. After retry succeeded, repeated idle confirmation in the same session emits zero extra calls.
        await coordinator.markNoActiveLiveActivity(forSessionID: 1)
        _ = await coordinator.sync(
            sessionID: 1,
            credentials: creds,
            transport: transport,
            preferences: .init(alertsEnabled: false, liveActivityEnabled: true, privacyLockscreen: true),
            force: false
        )
        let eventsAfterDedupe = await transport.events
        XCTAssertEqual(eventsAfterDedupe.count, 4, "Once fallback unregister succeeded, repeated idle polls must not resend")
    }

    /// P1-2 (r4) regression A: while Hub A's `endScopedActivities` (`activity.end`) is suspended,
    /// user pairs Hub B, starts `act-hub-b`, and registers Hub B's activity update token.
    /// When Hub A's `endScopedActivities` resumes and calls `unregisterAndEndSession(oldSessionID)`,
    /// Hub B's Live Activity, `activityUpdateTokenHex`, `activeActivityId`, and `.registered` status
    /// must ALL remain untouched, while Hub A still receives remote `unregisterAPNs`.
    func testDelayedOldHubActivityEndDuringNewHubPairingPreservesNewHubActivityTokenAndStatus() async {
        actor LiveActivityRegistry {
            var activeIDs: Set<String> = ["act-hub-a"]
            var endedBatches: [Set<String>] = []

            func end(ids: Set<String>) {
                endedBatches.append(ids)
                activeIDs.subtract(ids)
            }

            func start(_ id: String) {
                activeIDs.insert(id)
            }
        }

        actor SessionGenBox {
            var value: Int = 2
            func set(_ v: Int) { value = v }
        }

        actor AsyncGate {
            private var entered = false
            private var released = false
            private var enterCont: CheckedContinuation<Void, Never>?
            private var releaseCont: CheckedContinuation<Void, Never>?

            func enterAndWait() async {
                entered = true
                enterCont?.resume()
                enterCont = nil
                if !released {
                    await withCheckedContinuation { cont in
                        releaseCont = cont
                    }
                }
            }

            func waitUntilEntered() async {
                if entered { return }
                await withCheckedContinuation { cont in
                    enterCont = cont
                }
            }

            func release() {
                released = true
                releaseCont?.resume()
                releaseCont = nil
            }
        }

        let hubA = HubCredentials(origin: "https://hub-a.example.com", deviceId: "dev-a", token: "tok-a-12345678", deviceName: "iPhone")
        let hubB = HubCredentials(origin: "https://hub-b.example.com", deviceId: "dev-b", token: "tok-b-12345678", deviceName: "iPhone")
        let transport = RecordingTransport()
        let coordinator = APNsSyncCoordinator(bundleId: "site.taoai.duomu", environment: .sandbox)
        let registry = LiveActivityRegistry()
        let genBox = SessionGenBox()
        let endActivityGate = AsyncGate()

        await coordinator.activateSession(1)
        _ = await coordinator.updateDeviceToken("aaaa1111bbbb2222")
        _ = await coordinator.updateActivityUpdateToken("aaaa999988887777", activityId: "act-hub-a", forSessionID: 1)
        _ = await coordinator.sync(
            sessionID: 1,
            credentials: hubA,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: true
        )

        let plan = ScopedUnpairPlan(
            oldSessionID: 1,
            unpairGeneration: 2,
            oldCredentials: hubA,
            wasDemoMode: false,
            oldActivityIDs: ["act-hub-a"]
        )

        // Gate is placed inside `endScopedActivities` (BEFORE old Hub A calls unregisterAPNs).
        let unpairTask = Task {
            await plan.executeAsyncCleanup(
                endScopedActivities: { ids in
                    await endActivityGate.enterAndWait()
                    await registry.end(ids: ids)
                },
                unregisterAPNs: { sid, creds in
                    _ = await coordinator.unregisterAndEndSession(sessionID: sid, credentials: creds, transport: transport)
                },
                revokeDevice: { _ in },
                currentGeneration: {
                    await genBox.value
                }
            )
        }

        await endActivityGate.waitUntilEntered()

        // While Hub A's `activity.end` is suspended, user pairs Hub B (session 3), starts `act-hub-b`,
        // and registers Hub B's update token + activity ID.
        await genBox.set(3)
        await coordinator.activateSession(3)
        await registry.start("act-hub-b")
        _ = await coordinator.updateActivityUpdateToken("bbbb3333cccc4444", activityId: "act-hub-b", forSessionID: 3)
        let hubBRegisteredState = await coordinator.sync(
            sessionID: 3,
            credentials: hubB,
            transport: transport,
            preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
            force: true
        )
        XCTAssertEqual(hubBRegisteredState.activeActivityId, "act-hub-b")
        XCTAssertEqual(hubBRegisteredState.activityUpdateTokenHex, "bbbb3333cccc4444")

        // Resume Hub A's `activity.end` -> triggers Hub A's `unregisterAndEndSession(sessionID: 1)`.
        await endActivityGate.release()
        let stillUnpaired = await unpairTask.value

        XCTAssertFalse(stillUnpaired, "Old unpair must detect generation moved to Hub B")
        let remainingActivities = await registry.activeIDs
        XCTAssertEqual(remainingActivities, ["act-hub-b"], "Hub A teardown must only end act-hub-a and keep act-hub-b")

        let finalState = await coordinator.currentState()
        XCTAssertEqual(finalState.activeActivityId, "act-hub-b", "Old unpair must never clear Hub B's activeActivityId")
        XCTAssertEqual(finalState.activityUpdateTokenHex, "bbbb3333cccc4444", "Old unpair must never clear Hub B's activityUpdateTokenHex")
        if case .registered = finalState.status {
            // Expected: Hub B remains registered.
        } else {
            XCTFail("Old unpair must never reset Hub B's registered status to \(finalState.status)")
        }

        let unregisteredOrigins = await transport.unregisteredOrigins
        XCTAssertEqual(unregisteredOrigins, [hubA.origin], "Old Hub A must still be unregistered remotely without touching Hub B")
    }

    /// P1-2 (r4) regression B: even when Hub B activates with the immediately consecutive session ID
    /// (`oldSessionID + 1`) while Hub A's remote `unregisterAPNs` is suspended in flight, Hub A's
    /// unregister completion must never wipe Hub B's activity token, ID, or registered status.
    func testNewHubPairingWithConsecutiveSessionIDDuringSuspendedUnregisterPreservesNewHubState() async {
        let hubA = HubCredentials(origin: "https://hub-a.example.com", deviceId: "dev-a", token: "tok-a-12345678", deviceName: "iPhone")
        let hubB = HubCredentials(origin: "https://hub-b.example.com", deviceId: "dev-b", token: "tok-b-12345678", deviceName: "iPhone")
        let transport = RecordingTransport(gateUnregister: true)
        let coordinator = APNsSyncCoordinator(bundleId: "site.taoai.duomu", environment: .sandbox)

        await coordinator.activateSession(1)
        _ = await coordinator.updateDeviceToken("aaaa1111bbbb2222")
        _ = await coordinator.updateActivityUpdateToken("aaaa999988887777", activityId: "act-hub-a", forSessionID: 1)

        let unpairTask = Task {
            await coordinator.unregisterAndEndSession(sessionID: 1, credentials: hubA, transport: transport)
        }
        await transport.waitUntilUnregisterEntered()

        // Hub B pairs with sessionID = 2 (== oldSessionID + 1) while Hub A's unregister is suspended.
        await coordinator.activateSession(2)
        _ = await coordinator.updateActivityUpdateToken("dddd5555eeee6666", activityId: "act-hub-b2", forSessionID: 2)
        let hubBSyncTask = Task {
            await coordinator.sync(
                sessionID: 2,
                credentials: hubB,
                transport: transport,
                preferences: .init(alertsEnabled: true, liveActivityEnabled: true, privacyLockscreen: true),
                force: true
            )
        }
        try? await Task.sleep(nanoseconds: 10_000_000)

        await transport.releaseUnregister()
        _ = await unpairTask.value
        let hubBState = await hubBSyncTask.value

        XCTAssertEqual(hubBState.activeActivityId, "act-hub-b2")
        XCTAssertEqual(hubBState.activityUpdateTokenHex, "dddd5555eeee6666")
        if case .registered = hubBState.status {
            // Expected: Hub B registered cleanly right after Hub A's serialized unregister finished.
        } else {
            XCTFail("Expected Hub B to end in `.registered`, got \(hubBState.status)")
        }

        let finalState = await coordinator.currentState()
        XCTAssertEqual(finalState.activeActivityId, "act-hub-b2")
        XCTAssertEqual(finalState.activityUpdateTokenHex, "dddd5555eeee6666")
        if case .registered = finalState.status {
            // Expected.
        } else {
            XCTFail("Expected coordinator to stay `.registered` for Hub B, got \(finalState.status)")
        }
    }
}
