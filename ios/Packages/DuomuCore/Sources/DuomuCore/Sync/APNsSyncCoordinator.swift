import Foundation

/// Serialized, session-generation-scoped APNs registration coordinator.
///
/// Guarantees:
/// - At most one `/api/push/apns/register` or `/api/push/apns/unregister` request is in flight at a time.
/// - Every `sync` carries the caller's `sessionID`; once `unregisterAndEndSession(sessionID:...)` or
///   `activateSession(_:)` advances `minValidSessionID`, any late token callback or toggle captured
///   for an older session is deterministically dropped—even while `unregisterAPNs` is suspended in flight.
/// - `alerts_enabled` and `live_activity_enabled` are independent booleans matching Hub `/api/push/apns/register`:
///   registration stays active whenever `alertsEnabled || liveActivityEnabled`, and only calls
///   `/api/push/apns/unregister` when both are disabled or on explicit unpair.
/// - `markNoActiveLiveActivity()` arms `clear_activity_update = true` on cold start or terminal activity
///   transition even when no local token has arrived yet (using the authenticated device session, and
///   falling back to `/api/push/apns/unregister` if Hub returns HTTP 400 because the cleared update token
///   was the only remaining token). Once acknowledged for a session, repeated idle confirmations do NOT
///   re-send `clear_activity_update = true` (preserving Hub delivery backoff) until a new activity runs
///   or the session changes.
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
        let sessionID: Int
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

    private var minValidSessionID: Int = 0
    private var deviceTokenHex: String?
    private var pushToStartTokenHex: String?
    private var activityUpdateTokenHex: String?
    private var activeActivityId: String?
    private var shouldClearActivityUpdate: Bool = false
    private var clearedNoActivitySessionID: Int?
    private var lastSubmittedPayload: APNsRegistrationPayload?
    private var lastSubmittedSessionID: Int?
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
            clearedNoActivitySessionID = nil
        } else if cleanToken != nil {
            shouldClearActivityUpdate = false
            clearedNoActivitySessionID = nil
        }
        guard changed else { return false }
        activityUpdateTokenHex = cleanToken
        activeActivityId = cleanId
        return true
    }

    /// Called when ActivityKit confirms there are zero active/pending Live Activities
    /// (on cold start, after `.ended`/`.dismissed`, or after an existing activity is ended).
    /// Arms `clear_activity_update = true` once per session (or whenever an activity that
    /// previously ran ends), without repeatedly re-arming during idle foreground polls.
    public func markNoActiveLiveActivity(forSessionID sessionID: Int? = nil) {
        let hadActiveToken = activityUpdateTokenHex != nil || activeActivityId != nil
        activityUpdateTokenHex = nil
        activeActivityId = nil

        let targetSession = sessionID ?? minValidSessionID
        if hadActiveToken || clearedNoActivitySessionID != targetSession {
            shouldClearActivityUpdate = true
            clearedNoActivitySessionID = nil
        }
    }

    /// Marks `sessionID` as the minimum valid session, dropping any queued work from older sessions.
    public func activateSession(_ sessionID: Int) {
        if sessionID > minValidSessionID {
            minValidSessionID = sessionID
        }
        if let desired = desiredSync, desired.sessionID < minValidSessionID {
            desiredSync = nil
        }
        clearedNoActivitySessionID = nil
        lastSubmittedPayload = nil
        lastSubmittedSessionID = nil
        status = .idle
    }

    public func sync(
        sessionID: Int,
        credentials: HubCredentials?,
        transport: HubTransportProtocol,
        preferences: PreferencesSnapshot,
        force: Bool = false
    ) async -> StateSnapshot {
        // Reject any stale callback captured before an unpair or session switch.
        guard sessionID >= minValidSessionID else {
            return currentState()
        }
        let mergedForce = force || (desiredSync?.sessionID == sessionID && (desiredSync?.force ?? false))
        desiredSync = DesiredSync(
            sessionID: sessionID,
            credentials: credentials,
            transport: transport,
            preferences: preferences,
            force: mergedForce
        )
        await drain()
        return currentState()
    }

    /// Immediately invalidates `sessionID` (and all older sessions) BEFORE suspending on network I/O,
    /// clears activity token state, sets `.idle`, and executes `/api/push/apns/unregister` strictly serialized.
    public func unregisterAndEndSession(
        sessionID: Int,
        credentials: HubCredentials?,
        transport: HubTransportProtocol
    ) async -> StateSnapshot {
        let nextValid = max(minValidSessionID, sessionID + 1)
        minValidSessionID = nextValid
        if let desired = desiredSync, desired.sessionID < nextValid {
            desiredSync = nil
        }
        activityUpdateTokenHex = nil
        activeActivityId = nil
        shouldClearActivityUpdate = false
        clearedNoActivitySessionID = nil
        lastSubmittedPayload = nil
        lastSubmittedSessionID = nil
        status = .idle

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
                lastSubmittedSessionID = nil
                shouldClearActivityUpdate = false
                status = .idle
                continue
            }

            guard let request = desiredSync else { break }
            desiredSync = nil

            // Drop requests superseded by an unpair or session switch.
            guard request.sessionID >= minValidSessionID else { continue }

            guard let credentials = request.credentials else {
                status = .idle
                lastSubmittedPayload = nil
                lastSubmittedSessionID = nil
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
                if request.sessionID >= minValidSessionID {
                    lastSubmittedPayload = nil
                    lastSubmittedSessionID = nil
                    shouldClearActivityUpdate = false
                    clearedNoActivitySessionID = request.sessionID
                    status = .idle
                }
                continue
            }

            let wantsClearOnly = shouldClearActivityUpdate && activityUpdateTokenHex == nil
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
                clearActivityUpdate: wantsClearOnly
            )

            // Allow authenticated paired device to send a clear-only request even when
            // no local device/push-to-start token has arrived yet (e.g. cold start after restart).
            guard payload.hasAnyToken || wantsClearOnly else { continue }
            if !request.force,
               lastSubmittedSessionID == request.sessionID,
               payload == lastSubmittedPayload {
                continue
            }

            status = .registering
            do {
                try await request.transport.registerAPNs(credentials, payload: payload)
                if request.sessionID >= minValidSessionID {
                    lastSubmittedPayload = payload
                    lastSubmittedSessionID = request.sessionID
                    if payload.clearActivityUpdate && activityUpdateTokenHex == nil {
                        shouldClearActivityUpdate = false
                        clearedNoActivitySessionID = request.sessionID
                    }
                    status = .registered(Date())
                }
            } catch let error as HubClientError where error.isNotFoundOrUnsupported {
                if request.sessionID >= minValidSessionID {
                    status = .unsupportedOnHub
                }
            } catch let error as HubClientError where !payload.hasAnyToken && payload.clearActivityUpdate && isBadRequest(error) {
                // Hub rejected tokenless clear (HTTP 400: no remaining tokens after clearing stale update token).
                // Delete the device's APNs registration so no stale update token lingers on Hub.
                try? await request.transport.unregisterAPNs(credentials, deviceToken: nil)
                if request.sessionID >= minValidSessionID {
                    shouldClearActivityUpdate = false
                    clearedNoActivitySessionID = request.sessionID
                    lastSubmittedPayload = nil
                    lastSubmittedSessionID = nil
                    status = .idle
                }
            } catch {
                if request.sessionID >= minValidSessionID {
                    status = .failed(error.localizedDescription)
                }
            }
        }
    }

    private func isBadRequest(_ error: HubClientError) -> Bool {
        if case .httpStatus(400) = error {
            return true
        }
        return false
    }
}
