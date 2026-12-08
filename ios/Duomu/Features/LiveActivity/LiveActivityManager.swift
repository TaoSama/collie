import Foundation
import DuomuCore
#if canImport(ActivityKit) && os(iOS)
import ActivityKit
#endif

/// Manages the ActivityKit Dynamic Island & Lock Screen Live Activity lifecycle:
/// - Subscribes to iOS 17.2+ `pushToStartTokenUpdates` so Hub APNs can remotely start activities
/// - Continuously observes `Activity.activityUpdates` for the entire app lifecycle so remotely
///   started activities (including background wakeups) immediately register their `pushTokenUpdates`
///   and clear Hub registration when ended or dismissed via `activityStateUpdates`
/// - Explicitly notifies `onConfirmedNoActiveActivity` when zero active/pending activities exist
///   (on launch/restart, after terminal state, or after `endAll`) so Hub drops stale update tokens
/// - Always supplies `ActivityContent(state:staleDate:)` with the 7-minute freshness window
/// - In foreground: starts, updates, or recreates activities approaching Apple's 8-hour cap
/// - In background refresh: updates existing activities or ends idle ones (never promises background start)
@MainActor
final class LiveActivityManager: ObservableObject {
    @Published private(set) var isActivityActive: Bool = false
    @Published private(set) var areActivitiesEnabled: Bool = false

    private var pushToStartTask: Task<Void, Never>?
    private var activityUpdatesTask: Task<Void, Never>?
    private var activityObservationTasks: [String: (tokenTask: Task<Void, Never>, stateTask: Task<Void, Never>)] = [:]
    private var endingActivityIDs: Set<String> = []
    private var lastStartedAt: Date?

    private let maxLifetimeBeforeRefresh: TimeInterval = 7.5 * 60 * 60

    var onPushToStartToken: ((String) -> Void)?
    var onActivityUpdateToken: ((String?, String?) -> Void)?
    var onConfirmedNoActiveActivity: (() -> Void)?

    init() {
        refreshAuthorizationStatus()
    }

    deinit {
        pushToStartTask?.cancel()
        activityUpdatesTask?.cancel()
        for entry in activityObservationTasks.values {
            entry.tokenTask.cancel()
            entry.stateTask.cancel()
        }
    }

    func refreshAuthorizationStatus() {
        #if canImport(ActivityKit) && os(iOS)
        areActivitiesEnabled = ActivityAuthorizationInfo().areActivitiesEnabled
        isActivityActive = Activity<DuomuActivityAttributes>.activities.contains(where: { Self.isAliveState($0.activityState) })
        #else
        areActivitiesEnabled = false
        isActivityActive = false
        #endif
    }

    func startObservingTokens() {
        #if canImport(ActivityKit) && os(iOS)
        refreshAuthorizationStatus()

        if #available(iOS 17.2, *) {
            pushToStartTask?.cancel()
            pushToStartTask = Task { [weak self] in
                for await tokenData in Activity<DuomuActivityAttributes>.pushToStartTokenUpdates {
                    if Task.isCancelled { break }
                    let hex = tokenData.hexTokenString
                    await MainActor.run {
                        self?.onPushToStartToken?(hex)
                    }
                }
            }
        }

        // Observe all existing activities immediately, or confirm none exist so Hub clears
        // any stale update token left over from a previous app process.
        let existingActivities = Activity<DuomuActivityAttributes>.activities
        let aliveActivities = existingActivities.filter { Self.isAliveState($0.activityState) }
        for existing in existingActivities {
            observeActivity(existing)
        }
        if aliveActivities.isEmpty {
            onConfirmedNoActiveActivity?()
        }

        // Continuously observe newly created activities, including remote APNs push-to-start wakeups.
        activityUpdatesTask?.cancel()
        activityUpdatesTask = Task { [weak self] in
            for await activity in Activity<DuomuActivityAttributes>.activityUpdates {
                if Task.isCancelled { break }
                await MainActor.run {
                    self?.observeActivity(activity)
                }
            }
        }
        #endif
    }

    func reconcile(
        dashboard: Dashboard,
        origin: String,
        deviceId: String,
        liveEnabled: Bool,
        liveRunningEnabled: Bool,
        privacyLockscreen: Bool,
        anomalyEnteredAt: [String: Date],
        allowStartingNew: Bool
    ) async {
        #if canImport(ActivityKit) && os(iOS)
        refreshAuthorizationStatus()
        guard areActivitiesEnabled, liveEnabled else {
            await endAll(immediate: true, notifyIfAlreadyEmpty: false)
            return
        }

        let now = Date()
        let plan = LiveNoticePolicy.plan(
            dashboard: dashboard,
            liveEnabled: liveEnabled,
            liveRunningEnabled: liveRunningEnabled,
            now: now,
            anomalyEnteredAt: anomalyEnteredAt
        )

        guard let contentState = LiveNoticePolicy.makeContentState(
            dashboard: dashboard,
            plan: plan,
            privacyLockscreen: privacyLockscreen
        ) else {
            if plan.canWithdrawPrimary {
                await endAll(immediate: true, notifyIfAlreadyEmpty: false)
            }
            return
        }

        let content = ActivityContent(state: contentState, staleDate: contentState.staleDate)
        let existingActivities = Activity<DuomuActivityAttributes>.activities.filter { activity in
            guard !endingActivityIDs.contains(activity.id) else { return false }
            let attrs = activity.attributes
            if attrs.hubOrigin == nil && attrs.deviceId == nil {
                return true
            }
            return attrs.hubOrigin == origin && attrs.deviceId == deviceId
        }

        if let current = existingActivities.first {
            // End duplicate activities if any exist.
            for extra in existingActivities.dropFirst() {
                stopObservingActivity(id: extra.id)
                await extra.end(content, dismissalPolicy: .immediate)
            }

            let approachingCap = lastStartedAt.map { now.timeIntervalSince($0) >= maxLifetimeBeforeRefresh } ?? false
            if allowStartingNew && (approachingCap || !Self.isAliveState(current.activityState)) {
                stopObservingActivity(id: current.id)
                await current.end(content, dismissalPolicy: .immediate)
                await startNewActivity(origin: origin, deviceId: deviceId, content: content)
            } else {
                await current.update(content)
                observeActivity(current)
                isActivityActive = true
            }
        } else if allowStartingNew {
            await startNewActivity(origin: origin, deviceId: deviceId, content: content)
        }
        #endif
    }

    /// Returns the IDs of all Live Activities currently tracked by ActivityKit.
    /// Captured synchronously before an unpair/switch `await` so teardown only ends
    /// the outgoing session's activities and never touches a newly paired Hub's activity.
    func currentActivityIDs() -> Set<String> {
        #if canImport(ActivityKit) && os(iOS)
        return Set(Activity<DuomuActivityAttributes>.activities.map(\.id))
        #else
        return []
        #endif
    }

    /// Ends only the Live Activities matching `ids`, leaving any newer session's activities
    /// and observers untouched.
    func endActivities(ids: Set<String>, immediate: Bool = true, notifyIfEmpty: Bool = false) async {
        #if canImport(ActivityKit) && os(iOS)
        guard !ids.isEmpty else { return }
        endingActivityIDs.formUnion(ids)
        defer { endingActivityIDs.subtract(ids) }
        for id in ids {
            stopObservingActivity(id: id)
        }
        for activity in Activity<DuomuActivityAttributes>.activities where ids.contains(activity.id) {
            await activity.end(nil, dismissalPolicy: immediate ? .immediate : .default)
        }
        refreshAuthorizationStatus()
        if !isActivityActive {
            lastStartedAt = nil
            if notifyIfEmpty {
                onConfirmedNoActiveActivity?()
            }
        }
        #endif
    }

    func endAll(immediate: Bool = true, notifyIfAlreadyEmpty: Bool = false) async {
        #if canImport(ActivityKit) && os(iOS)
        let hadActivities = !Activity<DuomuActivityAttributes>.activities.isEmpty || !activityObservationTasks.isEmpty
        for id in Array(activityObservationTasks.keys) {
            stopObservingActivity(id: id)
        }
        for activity in Activity<DuomuActivityAttributes>.activities {
            await activity.end(nil, dismissalPolicy: immediate ? .immediate : .default)
        }
        isActivityActive = false
        lastStartedAt = nil
        if hadActivities || notifyIfAlreadyEmpty {
            onConfirmedNoActiveActivity?()
        }
        #endif
    }

    #if canImport(ActivityKit) && os(iOS)
    private static func isAliveState(_ state: ActivityState) -> Bool {
        switch state {
        case .active, .stale:
            return true
        case .pending:
            return true
        case .ended, .dismissed:
            return false
        @unknown default:
            return false
        }
    }

    private func startNewActivity(
        origin: String,
        deviceId: String,
        content: ActivityContent<DuomuLiveContentState>
    ) async {
        let attributes = DuomuActivityAttributes(source: "duomu", hubOrigin: origin, deviceId: deviceId)
        do {
            let activity = try Activity.request(
                attributes: attributes,
                content: content,
                pushType: .token
            )
            lastStartedAt = Date()
            isActivityActive = true
            observeActivity(activity)
        } catch {
            // Fall back to local-only Live Activity when APNs push entitlement is unavailable
            // (for example on iOS Simulator or unsigned local builds).
            do {
                let activity = try Activity.request(
                    attributes: attributes,
                    content: content,
                    pushType: nil
                )
                lastStartedAt = Date()
                isActivityActive = true
                observeActivity(activity)
            } catch {
                refreshAuthorizationStatus()
            }
        }
    }

    private func observeActivity(_ activity: Activity<DuomuActivityAttributes>) {
        let actId = activity.id
        guard activityObservationTasks[actId] == nil else { return }

        let tokenTask = Task { [weak self] in
            if let existing = activity.pushToken {
                await MainActor.run {
                    self?.onActivityUpdateToken?(existing.hexTokenString, actId)
                }
            }
            for await tokenData in activity.pushTokenUpdates {
                if Task.isCancelled { break }
                let hex = tokenData.hexTokenString
                await MainActor.run {
                    self?.onActivityUpdateToken?(hex, actId)
                }
            }
        }

        let stateTask = Task { [weak self] in
            for await state in activity.activityStateUpdates {
                if Task.isCancelled { break }
                await MainActor.run {
                    self?.handleActivityStateChange(activityId: actId, state: state)
                }
            }
        }

        activityObservationTasks[actId] = (tokenTask: tokenTask, stateTask: stateTask)
        refreshAuthorizationStatus()
    }

    private func handleActivityStateChange(activityId: String, state: ActivityState) {
        switch state {
        case .active, .stale, .pending:
            refreshAuthorizationStatus()
        case .ended, .dismissed:
            stopObservingActivity(id: activityId)
            refreshAuthorizationStatus()
            if let remaining = Activity<DuomuActivityAttributes>.activities.first(where: { Self.isAliveState($0.activityState) }) {
                observeActivity(remaining)
                if let token = remaining.pushToken {
                    onActivityUpdateToken?(token.hexTokenString, remaining.id)
                }
            } else {
                lastStartedAt = nil
                onConfirmedNoActiveActivity?()
            }
        @unknown default:
            refreshAuthorizationStatus()
        }
    }

    private func stopObservingActivity(id: String) {
        guard let tasks = activityObservationTasks.removeValue(forKey: id) else { return }
        tasks.tokenTask.cancel()
        tasks.stateTask.cancel()
    }
    #endif
}
