import Foundation

public struct SharedDashboardSnapshot: Codable, Equatable, Sendable {
    public let dashboard: Dashboard
    public let origin: String?
    public let deviceId: String?
    public let isDemoMode: Bool
    public let privacyLockscreen: Bool
    public let syncStatus: SyncStatus
    public let savedAt: Date

    public init(
        dashboard: Dashboard,
        origin: String?,
        deviceId: String? = nil,
        isDemoMode: Bool,
        privacyLockscreen: Bool = true,
        syncStatus: SyncStatus,
        savedAt: Date = Date()
    ) {
        self.dashboard = dashboard
        self.origin = origin
        self.deviceId = deviceId
        self.isDemoMode = isDemoMode
        self.privacyLockscreen = privacyLockscreen
        self.syncStatus = syncStatus
        self.savedAt = savedAt
    }

    enum CodingKeys: String, CodingKey {
        case dashboard
        case origin
        case deviceId
        case isDemoMode
        case privacyLockscreen
        case syncStatus
        case savedAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.dashboard = try c.decode(Dashboard.self, forKey: .dashboard)
        self.origin = try c.decodeIfPresent(String.self, forKey: .origin)
        self.deviceId = try c.decodeIfPresent(String.self, forKey: .deviceId)
        self.isDemoMode = try c.decodeIfPresent(Bool.self, forKey: .isDemoMode) ?? false
        // Fail closed for lock-screen privacy if an older snapshot lacks the field.
        self.privacyLockscreen = try c.decodeIfPresent(Bool.self, forKey: .privacyLockscreen) ?? true
        self.syncStatus = try c.decodeIfPresent(SyncStatus.self, forKey: .syncStatus) ?? .unpaired
        self.savedAt = try c.decodeIfPresent(Date.self, forKey: .savedAt) ?? Date()
    }
}

/// Lock-screen redaction and cross-Hub scope validation helpers shared by widgets,
/// Live Activities, and main-app intents.
public enum MailboxPrivacy {
    /// Returns the secondary text for the lock-screen rectangular widget.
    /// When `privacyLockscreen` is enabled (the default), strictly returns counts only
    /// and never exposes decision summaries, task titles, or worker names.
    public static func accessoryBodyText(dashboard: Dashboard, privacyLockscreen: Bool) -> String {
        let counts = dashboard.statusCounts
        if privacyLockscreen {
            return "待回复 \(counts.awaitingReply) · 进行中 \(counts.inProgress) · 完成 \(counts.completedToday)"
        }
        if let first = dashboard.pending.first {
            let headline = ChoiceLabels.decisionHeadline(
                summary: first.summary,
                taskTitle: first.taskTitle,
                task: first.task
            )
            if !headline.isEmpty {
                return headline
            }
        }
        return "进行中 \(counts.inProgress) · 今日完成 \(counts.completedToday)"
    }
}

public enum QuickAckScopeTarget: Equatable, Sendable {
    case hub(HubCredentials)
    case demo(SharedDashboardSnapshot)
    case rejected
}

public enum QuickAckScopeGuard {
    /// Validates that a widget or Live Activity quick-ack intent still belongs to the
    /// currently active Hub and paired device before submitting any network request.
    /// Fails closed when scope metadata is absent or mismatched.
    public static func resolve(
        expectedOrigin: String,
        expectedDeviceId: String,
        activeCredentials: HubCredentials?,
        cachedSnapshot: SharedDashboardSnapshot?
    ) -> QuickAckScopeTarget {
        let normalizedOrigin = expectedOrigin.trimmingCharacters(in: .whitespacesAndNewlines)
        let normalizedDeviceId = expectedDeviceId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !normalizedOrigin.isEmpty else { return .rejected }

        if let creds = activeCredentials {
            guard !normalizedDeviceId.isEmpty else { return .rejected }
            guard creds.origin == normalizedOrigin, creds.deviceId == normalizedDeviceId else {
                return .rejected
            }
            return .hub(creds)
        }

        if normalizedOrigin == DemoHubClient.demoOrigin,
           let cached = cachedSnapshot,
           cached.isDemoMode,
           cached.origin == DemoHubClient.demoOrigin {
            return .demo(cached)
        }

        return .rejected
    }
}

/// Persists dashboard snapshots as an atomic JSON file inside the App Group container directory.
/// Avoids shared `UserDefaults(suiteName:)` in the Widget Extension so `DuomuWidgets` stays
/// strictly compliant with Apple Privacy Manifest Required Reason APIs.
public final class SharedSnapshotStore: @unchecked Sendable {
    private let fileURL: URL

    public init(appGroupID: String = DuomuRuntimeConfig.appGroupID, filename: String = "shared-dashboard.json") {
        if let containerURL = FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: appGroupID) {
            self.fileURL = containerURL.appendingPathComponent(filename)
        } else {
            let fallback = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
                ?? FileManager.default.temporaryDirectory
            self.fileURL = fallback.appendingPathComponent(filename)
        }
    }

    public init(fileURL: URL) {
        self.fileURL = fileURL
    }

    public func load() -> SharedDashboardSnapshot? {
        guard let data = try? Data(contentsOf: fileURL) else { return nil }
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        return try? decoder.decode(SharedDashboardSnapshot.self, from: data)
    }

    public func save(_ snapshot: SharedDashboardSnapshot) {
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .iso8601
        guard let data = try? encoder.encode(snapshot) else { return }
        let dir = fileURL.deletingLastPathComponent()
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        try? data.write(to: fileURL, options: .atomic)
    }

    public func clear() {
        try? FileManager.default.removeItem(at: fileURL)
    }
}
