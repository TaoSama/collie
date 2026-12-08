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
        let keychain = KeychainCredentialStore()
        let executor = QuickAckExecutor(
            snapshotStore: SharedSnapshotStore(),
            readCurrentCredentials: { keychain.load() },
            transport: HubClient(),
            onCommitted: { WidgetCenter.shared.reloadAllTimelines() }
        )
        _ = await executor.execute(
            decisionId: decisionId,
            expectedOrigin: expectedOrigin,
            expectedDeviceId: expectedDeviceId
        )
        return .result()
    }
}
