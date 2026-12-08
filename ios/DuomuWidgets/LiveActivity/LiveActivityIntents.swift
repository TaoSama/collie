import Foundation
import AppIntents
import WidgetKit
import DuomuCore

/// Interactive Live Activity intent for acknowledging a check-type decision directly from
/// the Expanded Dynamic Island, Lock Screen Live Activity, or Home Screen Widget.
/// Compiled into BOTH `Duomu` (where iOS executes `LiveActivityIntent`) and `DuomuWidgets`.
struct AcknowledgeDecisionLiveIntent: LiveActivityIntent {
    static var title: LocalizedStringResource = "确认已看"
    static var description = IntentDescription("快速将待查看事项标记为已看")

    @Parameter(title: "Decision ID")
    var decisionId: String

    @Parameter(title: "Hub Origin")
    var expectedOrigin: String

    @Parameter(title: "Device ID")
    var expectedDeviceId: String

    init() {
        self.decisionId = ""
        self.expectedOrigin = ""
        self.expectedDeviceId = ""
    }

    init(decisionId: String, expectedOrigin: String, expectedDeviceId: String) {
        self.decisionId = decisionId
        self.expectedOrigin = expectedOrigin
        self.expectedDeviceId = expectedDeviceId
    }

    func perform() async throws -> some IntentResult {
        guard !decisionId.isEmpty else { return .result() }
        let snapshotStore = SharedSnapshotStore()
        let keychain = KeychainCredentialStore()
        let cached = snapshotStore.load()

        let target = QuickAckScopeGuard.resolve(
            expectedOrigin: expectedOrigin,
            expectedDeviceId: expectedDeviceId,
            activeCredentials: keychain.load(),
            cachedSnapshot: cached
        )

        switch target {
        case .hub(let creds):
            let origin = expectedOrigin
            let deviceId = expectedDeviceId
            let privacyLockscreen = cached?.privacyLockscreen ?? true
            let client = HubClient()
            let runner = CheckProtocol(
                readDecision: { id in try await client.fetchDecisionDetail(creds, id: id) },
                refreshPending: { id in
                    let pending = try await client.fetchPending(creds)
                    return pending.first(where: { $0.id == id })
                },
                postDecision: { action in
                    try await client.submitDecision(creds, id: action.id, choice: action.choice, reply: action.trimmedReply)
                    return true
                },
                isCurrent: {
                    guard let current = keychain.load() else { return false }
                    return current.origin == origin && current.deviceId == deviceId
                }
            )
            _ = try? await runner.run(action: .acknowledge(id: decisionId), fresh: false)
            if let current = keychain.load(), current.origin == origin, current.deviceId == deviceId,
               let refreshed = try? await client.fetchDashboard(creds) {
                snapshotStore.save(SharedDashboardSnapshot(
                    dashboard: refreshed,
                    origin: creds.origin,
                    deviceId: creds.deviceId,
                    isDemoMode: false,
                    privacyLockscreen: privacyLockscreen,
                    syncStatus: .synced,
                    savedAt: Date()
                ))
            }
        case .demo(let demoSnapshot):
            var updated = demoSnapshot.dashboard
            updated.pending.removeAll { $0.id == decisionId }
            snapshotStore.save(SharedDashboardSnapshot(
                dashboard: updated,
                origin: demoSnapshot.origin,
                deviceId: demoSnapshot.deviceId,
                isDemoMode: true,
                privacyLockscreen: demoSnapshot.privacyLockscreen,
                syncStatus: .synced,
                savedAt: Date()
            ))
        case .rejected:
            return .result()
        }

        WidgetCenter.shared.reloadAllTimelines()
        return .result()
    }
}
