import Foundation

/// Serialized, session-generation-scoped APNs registration coordinator.
///
/// Guarantees:
/// - At most one `/api/push/apns/register` or `/api/push/apns/unregister` request is in flight at a time.
/// - Rapid token updates, preference toggles (alerts / Live Activities / lock-screen privacy), and unpair
///   events never interleave or allow an older request to overwrite a newer preference or post-unpair state.
/// - `alerts_enabled` and `live_activity_enabled` are independent booleans matching Hub `/api/push/apns/register`:
///   registration stays active whenever `alertsEnabled || liveActivityEnabled`, and only calls
///   `/api/push/apns/unregister` when both are disabled or on explicit unpair.
public actor APNsSyncCoordinator {
    public struct PreferencesSnapshot: Equatable, Sendable {
        public let alertsEnabled: Bool
        public let liveActivityEnabled: Bool
        public let privacyLockscreen: Bool

        public init(alertsEnabled: Bool, liveActivityEnabled: Bool, privacyLockscreen: Bool) {
            self.alertsEnabled = alertsEnabled
            self.liveActivityEnabled = liveActivityEnabled
            self.privacyLockscreen = privacyLockscreen
        }
    }

    public struct StateSnapshot: Equatable, Sendable {
        public let deviceTokenHex: String?
        public let pushToStartTokenHex: String?
        public let activityUpdateTokenHex: String?
        public let activeActivityId: String?
        public let status: APNsSyncStatus
    }

    private struct DesiredSync {
        let generation: Int
        let credentials: HubCredentials?
        let transport: HubTransportProtocol
        let preferences: PreferencesSnapshot
        let force: Bool
    }

    private struct PendingUnregister {
        let credentials: HubCredentials
        let transport: HubTransportProtocol
        let deviceToken: String?
    }

    private let bundleId: String
    private let environment: APNsEnvironment

    private var sessionGeneration: Int = 0
    private var deviceTokenHex: String?
    private var pushToStartTokenHex: String?
    private var activityUpdateTokenHex: String?
    private var activeActivityId: String?
    private var shouldClearActivityUpdate: Bool = false
    private var lastSubmittedPayload: APNsRegistrationPayload?
    private var lastSubmittedGeneration: Int?
    private var status: APNsSyncStatus = .idle

    private var isDraining: Bool = false
    private var desiredSync: DesiredSync?
    private var pendingUnregister: PendingUnregister?
    private var drainWaiters: [CheckedContinuation<Void, Never>] = []

    public init(
        bundleId: String = DuomuRuntimeConfig.mainBundleID,
        environment: APNsEnvironment = .current
    ) {
        self.bundleId = bundleId
        self.environment = environment
    }

    public func currentState() -> StateSnapshot {
        StateSnapshot(
            deviceTokenHex: deviceTokenHex,
            pushToStartTokenHex: pushToStartTokenHex,
            activityUpdateTokenHex: activityUpdateTokenHex,
            activeActivityId: activeActivityId,
            status: status
        )
    }

    public func updateDeviceToken(_ tokenHex: String) -> Bool {
        let normalized = tokenHex.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !normalized.isEmpty, normalized != deviceTokenHex else { return false }
        deviceTokenHex = normalized
        return true
    }

    public func updatePushToStartToken(_ tokenHex: String) -> Bool {
        let normalized = tokenHex.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !normalized.isEmpty, normalized != pushToStartTokenHex else { return false }
        pushToStartTokenHex = normalized
        return true
    }

    public func updateActivityUpdateToken(_ tokenHex: String?, activityId: String?) -> Bool {
        let normalized = tokenHex?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let cleanToken = (normalized?.isEmpty == true) ? nil : normalized
        let cleanId = (activityId?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == true) ? nil : activityId

        let changed = cleanToken != activityUpdateTokenHex || cleanId != activeActivityId
        if cleanToken == nil && activityUpdateTokenHex != nil {
            shouldClearActivityUpdate = true
        } else if cleanToken != nil {
            shouldClearActivityUpdate = false
        }
        guard changed else { return false }
        activityUpdateTokenHex = cleanToken
        activeActivityId = cleanId
        return true
    }

    public func beginNewSession() {
        sessionGeneration += 1
        desiredSync = nil
        lastSubmittedPayload = nil
        lastSubmittedGeneration = nil
        status = .idle
    }

    public func sync(
        credentials: HubCredentials?,
        transport: HubTransportProtocol,
        preferences: PreferencesSnapshot,
        force: Bool = false
    ) async -> StateSnapshot {
        let mergedForce = force || (desiredSync?.force ?? false)
        desiredSync = DesiredSync(
            generation: sessionGeneration,
            credentials: credentials,
            transport: transport,
            preferences: preferences,
            force: mergedForce
        )
        await drain()
        return currentState()
    }

    public func unregisterAndReset(
        credentials: HubCredentials?,
        transport: HubTransportProtocol
    ) async -> StateSnapshot {
        sessionGeneration += 1
        desiredSync = nil
        activityUpdateTokenHex = nil
        activeActivityId = nil
        shouldClearActivityUpdate = false
        lastSubmittedPayload = nil
        lastSubmittedGeneration = nil

        if let credentials {
            pendingUnregister = PendingUnregister(
                credentials: credentials,
                transport: transport,
                deviceToken: deviceTokenHex
            )
        }
        await drain()
        status = .idle
        return currentState()
    }

    private func drain() async {
        if isDraining {
            await withCheckedContinuation { continuation in
                drainWaiters.append(continuation)
            }
            return
        }
        isDraining = true
        defer {
            isDraining = false
            let waiters = drainWaiters
            drainWaiters.removeAll()
            for waiter in waiters {
                waiter.resume()
            }
        }

        while true {
            if let unreg = pendingUnregister {
                pendingUnregister = nil
                do {
                    try await unreg.transport.unregisterAPNs(unreg.credentials, deviceToken: unreg.deviceToken)
                } catch {
                    // Best-effort cleanup on unpair / full opt-out.
                }
                lastSubmittedPayload = nil
                lastSubmittedGeneration = nil
                shouldClearActivityUpdate = false
                status = .idle
                continue
            }

            guard let request = desiredSync else { break }
            desiredSync = nil

            // Drop requests superseded by a session switch or unpair.
            guard request.generation == sessionGeneration else { continue }

            guard let credentials = request.credentials else {
                status = .idle
                lastSubmittedPayload = nil
                lastSubmittedGeneration = nil
                continue
            }

            // Unregister only when BOTH alerts and Live Activities are turned off.
            if !request.preferences.alertsEnabled && !request.preferences.liveActivityEnabled {
                let tokenSnapshot = deviceTokenHex
                do {
                    try await request.transport.unregisterAPNs(credentials, deviceToken: tokenSnapshot)
                } catch {
                    // Best-effort opt-out.
                }
                if request.generation == sessionGeneration {
                    lastSubmittedPayload = nil
                    lastSubmittedGeneration = nil
                    shouldClearActivityUpdate = false
                    status = .idle
                }
                continue
            }

            let payload = APNsRegistrationPayload(
                deviceToken: deviceTokenHex,
                activityPushToStartToken: pushToStartTokenHex,
                activityUpdateToken: activityUpdateTokenHex,
                activityId: activeActivityId,
                environment: environment,
                bundleId: bundleId,
                privacyLockscreen: request.preferences.privacyLockscreen,
                liveActivityEnabled: request.preferences.liveActivityEnabled,
                alertsEnabled: request.preferences.alertsEnabled,
                clearActivityUpdate: shouldClearActivityUpdate && activityUpdateTokenHex == nil
            )

            guard payload.hasAnyToken else { continue }
            if !request.force,
               lastSubmittedGeneration == request.generation,
               payload == lastSubmittedPayload {
                continue
            }

            status = .registering
            do {
                try await request.transport.registerAPNs(credentials, payload: payload)
                if request.generation == sessionGeneration {
                    lastSubmittedPayload = payload
                    lastSubmittedGeneration = request.generation
                    if payload.clearActivityUpdate && activityUpdateTokenHex == nil {
                        shouldClearActivityUpdate = false
                    }
                    status = .registered(Date())
                }
            } catch let error as HubClientError where error.isNotFoundOrUnsupported {
                if request.generation == sessionGeneration {
                    status = .unsupportedOnHub
                }
            } catch {
                if request.generation == sessionGeneration {
                    status = .failed(error.localizedDescription)
                }
            }
        }
    }
}
