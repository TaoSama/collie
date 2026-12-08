import Foundation
#if canImport(Darwin)
import Darwin
#elseif canImport(Glibc)
import Glibc
#endif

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

/// Dedicated App Group JSON store for lock-screen privacy preference.
/// Written EXCLUSIVELY by the main app's Settings / AppState so background
/// Widget or Live Activity quick-ack intents can NEVER overwrite a user's
/// lock-screen privacy preference with a stale value.
/// Avoids `UserDefaults(suiteName:)` so `DuomuWidgets` stays compliant with
/// Apple Privacy Manifest Required Reason APIs.
public final class SharedPrivacyStore: @unchecked Sendable {
    private struct Payload: Codable {
        let lockscreenPrivacyEnabled: Bool
        let updatedAt: Date
    }

    public typealias AtomicWriter = @Sendable (Data, URL) throws -> Void

    private let fileURL: URL
    private let lockURL: URL
    private let inProcessLock = NSLock()
    private let writer: AtomicWriter

    public init(
        appGroupID: String = DuomuRuntimeConfig.appGroupID,
        filename: String = "shared-privacy.json",
        writer: @escaping AtomicWriter = SharedPrivacyStore.defaultAtomicWriter
    ) {
        let baseURL = SharedSnapshotStore.resolveContainerURL(appGroupID: appGroupID)
        self.fileURL = baseURL.appendingPathComponent(filename)
        self.lockURL = baseURL.appendingPathComponent("\(filename).lock")
        self.writer = writer
    }

    public init(
        fileURL: URL,
        writer: @escaping AtomicWriter = SharedPrivacyStore.defaultAtomicWriter
    ) {
        self.fileURL = fileURL
        self.lockURL = fileURL.appendingPathExtension("lock")
        self.writer = writer
    }

    public static let defaultAtomicWriter: AtomicWriter = { data, url in
        try data.write(to: url, options: .atomic)
    }

    /// Reads the authoritative lock-screen privacy preference.
    /// Fails closed (`true`, hide sensitive text) if absent, empty, unreadable, or corrupt.
    public func loadLockscreenPrivacy() -> Bool {
        withFileLock {
            guard let data = try? Data(contentsOf: fileURL), !data.isEmpty else { return true }
            let decoder = JSONDecoder()
            decoder.dateDecodingStrategy = .iso8601
            return (try? decoder.decode(Payload.self, from: data).lockscreenPrivacyEnabled) ?? true
        }
    }

    /// Exclusively called by the main app when initializing or changing Settings.
    /// Returns `true` if persisted to disk, or `false` if the write failed.
    ///
    /// Fail-closed guarantee when enabling privacy (`enabled == true`):
    /// Immediately invalidates any existing public (`false`) file BEFORE attempting
    /// the replacement write (removing it, or truncating to 0 bytes if unlink fails),
    /// so even on ENOSPC / EFBIG (`errno=27`) write failure, Widgets can NEVER continue
    /// reading a stale `false` permission.
    @discardableResult
    public func saveLockscreenPrivacy(_ enabled: Bool) -> Bool {
        withFileLock {
            if enabled {
                invalidateExistingFileUnlocked()
            }
            let encoder = JSONEncoder()
            encoder.dateEncodingStrategy = .iso8601
            guard let data = try? encoder.encode(Payload(lockscreenPrivacyEnabled: enabled, updatedAt: Date())) else {
                return false
            }
            let dir = fileURL.deletingLastPathComponent()
            do {
                try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
                try writer(data, fileURL)
                return true
            } catch {
                return false
            }
        }
    }

    private func invalidateExistingFileUnlocked() {
        guard FileManager.default.fileExists(atPath: fileURL.path) else { return }
        do {
            try FileManager.default.removeItem(at: fileURL)
        } catch {
            // Fallback if unlink fails: truncate in place to 0 bytes so decoder fails closed to `true`.
            _ = truncate(fileURL.path, 0)
        }
    }

    private func withFileLock<T>(_ body: () -> T) -> T {
        SharedFileLock.withLock(inProcessLock: inProcessLock, lockURL: lockURL, body)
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
    /// currently active Hub and paired device before submitting any network request
    /// or committing any refreshed snapshot. Fails closed when scope metadata is absent
    /// or mismatched.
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

/// Persists dashboard snapshots as an atomic JSON file inside the App Group container directory,
/// coordinated across App and Widget processes with an exclusive lock file.
/// Avoids shared `UserDefaults(suiteName:)` in the Widget Extension so `DuomuWidgets` stays
/// strictly compliant with Apple Privacy Manifest Required Reason APIs.
public final class SharedSnapshotStore: @unchecked Sendable {
    private let fileURL: URL
    private let lockURL: URL
    private let inProcessLock = NSLock()

    static func resolveContainerURL(appGroupID: String) -> URL {
        if let containerURL = FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: appGroupID) {
            return containerURL
        }
        return FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
            ?? FileManager.default.temporaryDirectory
    }

    public init(appGroupID: String = DuomuRuntimeConfig.appGroupID, filename: String = "shared-dashboard.json") {
        let baseURL = Self.resolveContainerURL(appGroupID: appGroupID)
        self.fileURL = baseURL.appendingPathComponent(filename)
        self.lockURL = baseURL.appendingPathComponent("\(filename).lock")
    }

    public init(fileURL: URL) {
        self.fileURL = fileURL
        self.lockURL = fileURL.appendingPathExtension("lock")
    }

    public func load() -> SharedDashboardSnapshot? {
        withFileLock {
            loadUnlocked()
        }
    }

    public func save(_ snapshot: SharedDashboardSnapshot) {
        withFileLock {
            saveUnlocked(snapshot)
        }
    }

    /// Re-validates the active session scope inside the same exclusive lock boundary as the
    /// snapshot write so a delayed background response from an old Hub or pre-unpair session
    /// can never overwrite a new Hub's snapshot or resurrect a cleared snapshot.
    @discardableResult
    public func saveIfScopeMatches(
        _ snapshot: SharedDashboardSnapshot,
        expectedOrigin: String,
        expectedDeviceId: String,
        currentCredentials: () -> HubCredentials?
    ) -> Bool {
        withFileLock {
            let target = QuickAckScopeGuard.resolve(
                expectedOrigin: expectedOrigin,
                expectedDeviceId: expectedDeviceId,
                activeCredentials: currentCredentials(),
                cachedSnapshot: loadUnlocked()
            )
            switch target {
            case .hub(let creds):
                guard !snapshot.isDemoMode,
                      snapshot.origin == creds.origin,
                      snapshot.deviceId == creds.deviceId else {
                    return false
                }
                saveUnlocked(snapshot)
                return true
            case .demo:
                guard snapshot.isDemoMode, snapshot.origin == DemoHubClient.demoOrigin else {
                    return false
                }
                saveUnlocked(snapshot)
                return true
            case .rejected:
                return false
            }
        }
    }

    public func clear() {
        withFileLock {
            try? FileManager.default.removeItem(at: fileURL)
        }
    }

    private func loadUnlocked() -> SharedDashboardSnapshot? {
        guard let data = try? Data(contentsOf: fileURL) else { return nil }
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        return try? decoder.decode(SharedDashboardSnapshot.self, from: data)
    }

    private func saveUnlocked(_ snapshot: SharedDashboardSnapshot) {
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .iso8601
        guard let data = try? encoder.encode(snapshot) else { return }
        let dir = fileURL.deletingLastPathComponent()
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        try? data.write(to: fileURL, options: .atomic)
    }

    private func withFileLock<T>(_ body: () -> T) -> T {
        SharedFileLock.withLock(inProcessLock: inProcessLock, lockURL: lockURL, body)
    }
}

private enum SharedFileLock {
    static func withLock<T>(inProcessLock: NSLock, lockURL: URL, _ body: () -> T) -> T {
        inProcessLock.lock()
        defer { inProcessLock.unlock() }

        let dir = lockURL.deletingLastPathComponent()
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)

        let fd = open(lockURL.path, O_CREAT | O_RDWR, 0o600)
        if fd >= 0 {
            _ = flock(fd, LOCK_EX)
            defer {
                _ = flock(fd, LOCK_UN)
                close(fd)
            }
            return body()
        }
        return body()
    }
}
