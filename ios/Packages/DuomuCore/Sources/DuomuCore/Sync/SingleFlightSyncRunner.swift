import Foundation

public enum DashboardSyncOutcome: Equatable, Sendable {
    case synced(Dashboard)
    case unauthorized
    case offline
    case cancelled
}

/// Runs dashboard fetches in an unstructured, single-flight task isolated from caller
/// cancellation (for example, SwiftUI `.refreshable` cancelling its structured child task
/// during pull-to-refresh view updates or scroll bounce).
///
/// Explicit session invalidation (`cancelInFlight()`) cancels any in-flight fetch so
/// unpair / Hub-switch teardown cannot publish stale snapshots or `.offline`.
@MainActor
public final class SingleFlightSyncRunner {
    private var nextToken: UInt64 = 0
    private var inFlightToken: UInt64?
    private var inFlightGeneration: Int?
    private var inFlightTask: Task<DashboardSyncOutcome, Never>?

    public init() {}

    public var isRunning: Bool {
        inFlightTask != nil
    }

    public func cancelInFlight() {
        inFlightTask?.cancel()
        inFlightTask = nil
        inFlightToken = nil
        inFlightGeneration = nil
    }

    /// Joins any in-flight sync for `generation`, or starts a new unstructured fetch task.
    /// Cancelling the *caller*'s task does NOT cancel the underlying network fetch.
    /// `onComplete` runs at most once on the MainActor after `inFlightTask` is cleared,
    /// before any waiting caller resumes.
    @discardableResult
    public func run(
        generation: Int,
        operation: @escaping @Sendable () async throws -> Dashboard,
        onComplete: @escaping @MainActor (DashboardSyncOutcome) async -> Void = { _ in }
    ) async -> DashboardSyncOutcome {
        if let existing = inFlightTask, inFlightGeneration == generation {
            return await existing.value
        }
        if inFlightGeneration != generation {
            cancelInFlight()
        }

        nextToken &+= 1
        let token = nextToken
        let task = Task<DashboardSyncOutcome, Never> { @MainActor [weak self] in
            let outcome: DashboardSyncOutcome
            do {
                let dashboard = try await operation()
                outcome = Task.isCancelled ? .cancelled : .synced(dashboard)
            } catch let error as HubClientError where error.isUnauthorized {
                outcome = Task.isCancelled ? .cancelled : .unauthorized
            } catch {
                if Task.isCancelled || HubClient.isCancellationError(error) {
                    outcome = .cancelled
                } else {
                    outcome = .offline
                }
            }

            if let self, self.inFlightToken == token {
                self.inFlightTask = nil
                self.inFlightToken = nil
                self.inFlightGeneration = nil
            }
            await onComplete(outcome)
            return outcome
        }

        inFlightToken = token
        inFlightGeneration = generation
        inFlightTask = task
        return await task.value
    }
}
