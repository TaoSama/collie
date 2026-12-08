import Foundation

/// Pure coordination helper for scoped session teardown (unpair / Hub switch).
///
/// Captures the outgoing session's credentials, generation, and Live Activity IDs
/// synchronously BEFORE the first `await` so that if a new Hub is paired while
/// the old Hub's `unregisterAPNs` or `revokeDevice` network call is still suspended,
/// the old teardown:
/// - Only ends the old session's captured activity IDs (never a newly paired Hub's activity),
/// - Never fires `clear_activity_update` onto the new Hub's APNs session, and
/// - Only publishes post-teardown UI state if no newer session has started.
public struct ScopedUnpairPlan: Equatable, Sendable {
    public let oldSessionID: Int
    public let unpairGeneration: Int
    public let oldCredentials: HubCredentials?
    public let wasDemoMode: Bool
    public let oldActivityIDs: Set<String>

    public init(
        oldSessionID: Int,
        unpairGeneration: Int,
        oldCredentials: HubCredentials?,
        wasDemoMode: Bool,
        oldActivityIDs: Set<String>
    ) {
        self.oldSessionID = oldSessionID
        self.unpairGeneration = unpairGeneration
        self.oldCredentials = oldCredentials
        self.wasDemoMode = wasDemoMode
        self.oldActivityIDs = oldActivityIDs
    }

    /// Executes the async teardown network & scoped activity cleanup without ever affecting
    /// activities or sessions started after `plan` was captured.
    ///
    /// Local APNs session invalidation (`endLocalAPNsSession`) is separated from the remote
    /// old-Hub `unregisterAPNs` call so that if a new Hub is paired while `endScopedActivities`
    /// is suspended, old-Hub teardown only unregisters the old Hub remotely and never clears
    /// the newly paired Hub's activity token, ID, or sync status.
    ///
    /// Returns `true` if the generation remained at `unpairGeneration` through completion.
    @discardableResult
    public func executeAsyncCleanup(
        endLocalAPNsSession: (@Sendable (Int) async -> Void)? = nil,
        endScopedActivities: @Sendable (Set<String>) async -> Void,
        unregisterAPNs: @Sendable (Int, HubCredentials?) async -> Void,
        revokeDevice: @Sendable (HubCredentials) async -> Void,
        currentGeneration: @Sendable () async -> Int
    ) async -> Bool {
        if let endLocalAPNsSession {
            await endLocalAPNsSession(oldSessionID)
        }
        if !oldActivityIDs.isEmpty {
            await endScopedActivities(oldActivityIDs)
        }
        await unregisterAPNs(oldSessionID, wasDemoMode ? nil : oldCredentials)
        if let oldCredentials, !wasDemoMode {
            await revokeDevice(oldCredentials)
        }
        return await currentGeneration() == unpairGeneration
    }
}
