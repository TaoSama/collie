import Foundation
import AppIntents
import WidgetKit
import DuomuCore

/// Interactive Live Activity intent for acknowledging a check-type decision directly from
/// the Expanded Dynamic Island or Lock Screen Live Activity.
struct AcknowledgeDecisionLiveIntent: LiveActivityIntent {
    static var title: LocalizedStringResource = "确认已看"
    static var description = IntentDescription("快速将待查看事项标记为已看")

    @Parameter(title: "Decision ID")
    var decisionId: String

    init() {
        self.decisionId = ""
    }

    init(decisionId: String) {
        self.decisionId = decisionId
    }

    func perform() async throws -> some IntentResult {
        guard !decisionId.isEmpty else { return .result() }
        let snapshotStore = SharedSnapshotStore()
        let keychain = KeychainCredentialStore()

        if let creds = keychain.load() {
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
                isCurrent: { true }
            )
            _ = try? await runner.run(action: .acknowledge(id: decisionId), fresh: false)
            if let refreshed = try? await client.fetchDashboard(creds) {
                snapshotStore.save(SharedDashboardSnapshot(
                    dashboard: refreshed,
                    origin: creds.origin,
                    isDemoMode: false,
                    syncStatus: .synced,
                    savedAt: Date()
                ))
            }
        } else if var cached = snapshotStore.load(), cached.isDemoMode {
            var updated = cached.dashboard
            updated.pending.removeAll { $0.id == decisionId }
            cached = SharedDashboardSnapshot(
                dashboard: updated,
                origin: cached.origin,
                isDemoMode: true,
                syncStatus: .synced,
                savedAt: Date()
            )
            snapshotStore.save(cached)
        }

        WidgetCenter.shared.reloadAllTimelines()
        return .result()
    }
}
