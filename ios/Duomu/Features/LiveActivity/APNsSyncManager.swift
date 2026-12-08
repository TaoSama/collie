import Foundation
import DuomuCore

/// Synchronizes iOS APNs tokens (standard alert device token, iOS 17.2+ ActivityKit push-to-start token,
/// and active Live Activity push update token + activity ID) with the paired Hub's `/api/push/apns/*` endpoints.
/// All network mutations are strictly serialized per pairing session by `APNsSyncCoordinator`.
@MainActor
final class APNsSyncManager: ObservableObject {
    @Published private(set) var deviceTokenHex: String?
    @Published private(set) var pushToStartTokenHex: String?
    @Published private(set) var activityUpdateTokenHex: String?
    @Published private(set) var activeActivityId: String?
    @Published private(set) var status: APNsSyncStatus = .idle

    private let coordinator = APNsSyncCoordinator()

    func updateDeviceToken(_ tokenHex: String) {
        let normalized = tokenHex.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !normalized.isEmpty, normalized != deviceTokenHex else { return }
        deviceTokenHex = normalized
        Task { _ = await coordinator.updateDeviceToken(normalized) }
    }

    func updatePushToStartToken(_ tokenHex: String) {
        let normalized = tokenHex.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !normalized.isEmpty, normalized != pushToStartTokenHex else { return }
        pushToStartTokenHex = normalized
        Task { _ = await coordinator.updatePushToStartToken(normalized) }
    }

    func updateActivityUpdateToken(_ tokenHex: String?, activityId: String?) {
        let cleanToken = tokenHex?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let normalizedToken = (cleanToken?.isEmpty == true) ? nil : cleanToken
        let cleanId = activityId?.trimmingCharacters(in: .whitespacesAndNewlines)
        let normalizedId = (cleanId?.isEmpty == true) ? nil : cleanId

        guard normalizedToken != activityUpdateTokenHex || normalizedId != activeActivityId else { return }
        activityUpdateTokenHex = normalizedToken
        activeActivityId = normalizedId
        Task { _ = await coordinator.updateActivityUpdateToken(normalizedToken, activityId: normalizedId) }
    }

    func beginNewSession() async {
        await coordinator.beginNewSession()
        let state = await coordinator.currentState()
        apply(state)
    }

    func syncIfNeeded(
        credentials: HubCredentials?,
        transport: HubTransportProtocol,
        alertsEnabled: Bool,
        liveActivityEnabled: Bool,
        privacyLockscreen: Bool,
        force: Bool = false
    ) async {
        // Ensure latest local tokens are reflected in the coordinator before draining.
        if let deviceTokenHex {
            _ = await coordinator.updateDeviceToken(deviceTokenHex)
        }
        if let pushToStartTokenHex {
            _ = await coordinator.updatePushToStartToken(pushToStartTokenHex)
        }
        _ = await coordinator.updateActivityUpdateToken(activityUpdateTokenHex, activityId: activeActivityId)

        let prefs = APNsSyncCoordinator.PreferencesSnapshot(
            alertsEnabled: alertsEnabled,
            liveActivityEnabled: liveActivityEnabled,
            privacyLockscreen: privacyLockscreen
        )
        let state = await coordinator.sync(
            credentials: credentials,
            transport: transport,
            preferences: prefs,
            force: force
        )
        apply(state)
    }

    func unregisterAndReset(credentials: HubCredentials?, transport: HubTransportProtocol) async {
        let state = await coordinator.unregisterAndReset(credentials: credentials, transport: transport)
        apply(state)
    }

    func sendTestPush(credentials: HubCredentials, transport: HubTransportProtocol) async -> APNsTestResult {
        do {
            return try await transport.sendAPNsTest(credentials, deviceToken: deviceTokenHex)
        } catch let error as HubClientError where error.isNotFoundOrUnsupported {
            return APNsTestResult(
                ok: false,
                detail: String(localized: "apns.test.unsupported", defaultValue: "当前 Hub 未启用 APNs 推送接口")
            )
        } catch {
            return APNsTestResult(ok: false, detail: error.localizedDescription)
        }
    }

    private func apply(_ snapshot: APNsSyncCoordinator.StateSnapshot) {
        deviceTokenHex = snapshot.deviceTokenHex
        pushToStartTokenHex = snapshot.pushToStartTokenHex
        activityUpdateTokenHex = snapshot.activityUpdateTokenHex
        activeActivityId = snapshot.activeActivityId
        status = snapshot.status
    }
}
