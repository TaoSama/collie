import Foundation
import DuomuCore

/// Synchronizes iOS APNs tokens (standard alert device token, iOS 17.2+ ActivityKit push-to-start token,
/// and active Live Activity push update token + activity ID) with the paired Hub's `/api/push/apns/*` endpoints.
@MainActor
final class APNsSyncManager: ObservableObject {
    @Published private(set) var deviceTokenHex: String?
    @Published private(set) var pushToStartTokenHex: String?
    @Published private(set) var activityUpdateTokenHex: String?
    @Published private(set) var activeActivityId: String?
    @Published private(set) var status: APNsSyncStatus = .idle

    private var lastSubmittedPayload: APNsRegistrationPayload?
    private var shouldClearActivityUpdate: Bool = false

    func updateDeviceToken(_ tokenHex: String) {
        guard !tokenHex.isEmpty, tokenHex != deviceTokenHex else { return }
        deviceTokenHex = tokenHex
    }

    func updatePushToStartToken(_ tokenHex: String) {
        guard !tokenHex.isEmpty, tokenHex != pushToStartTokenHex else { return }
        pushToStartTokenHex = tokenHex
    }

    func updateActivityUpdateToken(_ tokenHex: String?, activityId: String?) {
        let normalized = tokenHex?.isEmpty == true ? nil : tokenHex
        let normalizedId = activityId?.isEmpty == true ? nil : activityId
        if normalized == nil && activityUpdateTokenHex != nil {
            shouldClearActivityUpdate = true
        } else if normalized != nil {
            shouldClearActivityUpdate = false
        }
        guard normalized != activityUpdateTokenHex || normalizedId != activeActivityId else { return }
        activityUpdateTokenHex = normalized
        activeActivityId = normalizedId
    }

    func syncIfNeeded(
        credentials: HubCredentials?,
        transport: HubTransportProtocol,
        enabled: Bool,
        liveActivityEnabled: Bool,
        privacyLockscreen: Bool,
        force: Bool = false
    ) async {
        guard let credentials else {
            status = .idle
            lastSubmittedPayload = nil
            return
        }
        guard enabled else {
            await unregister(credentials: credentials, transport: transport)
            return
        }
        let payload = APNsRegistrationPayload(
            deviceToken: deviceTokenHex,
            activityPushToStartToken: pushToStartTokenHex,
            activityUpdateToken: activityUpdateTokenHex,
            activityId: activeActivityId,
            environment: .current,
            bundleId: DuomuRuntimeConfig.mainBundleID,
            privacyLockscreen: privacyLockscreen,
            liveActivityEnabled: liveActivityEnabled,
            alertsEnabled: enabled,
            clearActivityUpdate: shouldClearActivityUpdate && activityUpdateTokenHex == nil
        )
        guard payload.hasAnyToken else {
            return
        }
        if !force, payload == lastSubmittedPayload {
            return
        }

        status = .registering
        do {
            try await transport.registerAPNs(credentials, payload: payload)
            lastSubmittedPayload = payload
            shouldClearActivityUpdate = false
            status = .registered(Date())
        } catch let error as HubClientError where error.isNotFoundOrUnsupported {
            status = .unsupportedOnHub
        } catch {
            status = .failed(error.localizedDescription)
        }
    }

    func unregister(credentials: HubCredentials?, transport: HubTransportProtocol) async {
        guard let credentials else {
            lastSubmittedPayload = nil
            status = .idle
            return
        }
        do {
            try await transport.unregisterAPNs(credentials, deviceToken: deviceTokenHex)
        } catch {
            // Best-effort cleanup on unpair / toggle off.
        }
        lastSubmittedPayload = nil
        shouldClearActivityUpdate = false
        status = .idle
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

    func clearTokensOnUnpair() {
        activityUpdateTokenHex = nil
        activeActivityId = nil
        shouldClearActivityUpdate = false
        lastSubmittedPayload = nil
        status = .idle
    }
}
