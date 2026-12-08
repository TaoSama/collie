import Foundation

public struct SharedDashboardSnapshot: Codable, Equatable, Sendable {
    public let dashboard: Dashboard
    public let origin: String?
    public let isDemoMode: Bool
    public let syncStatus: SyncStatus
    public let savedAt: Date

    public init(
        dashboard: Dashboard,
        origin: String?,
        isDemoMode: Bool,
        syncStatus: SyncStatus,
        savedAt: Date = Date()
    ) {
        self.dashboard = dashboard
        self.origin = origin
        self.isDemoMode = isDemoMode
        self.syncStatus = syncStatus
        self.savedAt = savedAt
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
