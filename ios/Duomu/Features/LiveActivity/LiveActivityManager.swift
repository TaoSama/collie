import Foundation
import DuomuCore
#if canImport(ActivityKit) && os(iOS)
import ActivityKit
#endif

/// Manages the ActivityKit Dynamic Island & Lock Screen Live Activity lifecycle:
/// - Subscribes to iOS 17.2+ `pushToStartTokenUpdates` so Hub APNs can remotely start activities
/// - Subscribes to active activity `pushTokenUpdates` so Hub APNs can remotely update states
/// - Always supplies `ActivityContent(state:staleDate:)` with the 7-minute freshness window
/// - In foreground: starts, updates, or recreates activities approaching Apple's 8-hour cap
/// - In background refresh: updates existing activities or ends idle ones (never promises background start)
@MainActor
final class LiveActivityManager: ObservableObject {
    @Published private(set) var isActivityActive: Bool = false
    @Published private(set) var areActivitiesEnabled: Bool = false

    private var pushToStartTask: Task<Void, Never>?
    private var updateTokenTask: Task<Void, Never>?
    private var lastStartedAt: Date?

    private let maxLifetimeBeforeRefresh: TimeInterval = 7.5 * 60 * 60

    var onPushToStartToken: ((String) -> Void)?
    var onActivityUpdateToken: ((String?, String?) -> Void)?

    init() {
        refreshAuthorizationStatus()
    }

    func refreshAuthorizationStatus() {
        #if canImport(ActivityKit) && os(iOS)
        areActivitiesEnabled = ActivityAuthorizationInfo().areActivitiesEnabled
        isActivityActive = !Activity<DuomuActivityAttributes>.activities.isEmpty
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

        if let existing = Activity<DuomuActivityAttributes>.activities.first {
            observeUpdateToken(for: existing)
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
            await endAll(immediate: true)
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
                await endAll(immediate: true)
            }
            return
        }

        let content = ActivityContent(state: contentState, staleDate: contentState.staleDate)
        let existingActivities = Activity<DuomuActivityAttributes>.activities

        if let current = existingActivities.first {
            // End duplicate activities if any exist.
            for extra in existingActivities.dropFirst() {
                await extra.end(content, dismissalPolicy: .immediate)
            }

            let approachingCap = lastStartedAt.map { now.timeIntervalSince($0) >= maxLifetimeBeforeRefresh } ?? false
            if allowStartingNew && (approachingCap || current.activityState != .active) {
                await current.end(content, dismissalPolicy: .immediate)
                await startNewActivity(origin: origin, deviceId: deviceId, content: content)
            } else {
                await current.update(content)
                observeUpdateToken(for: current)
                isActivityActive = true
            }
        } else if allowStartingNew {
            await startNewActivity(origin: origin, deviceId: deviceId, content: content)
        }
        #endif
    }

    func endAll(immediate: Bool = true) async {
        #if canImport(ActivityKit) && os(iOS)
        updateTokenTask?.cancel()
        updateTokenTask = nil
        for activity in Activity<DuomuActivityAttributes>.activities {
            await activity.end(nil, dismissalPolicy: immediate ? .immediate : .default)
        }
        isActivityActive = false
        lastStartedAt = nil
        onActivityUpdateToken?(nil, nil)
        #endif
    }

    #if canImport(ActivityKit) && os(iOS)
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
            observeUpdateToken(for: activity)
        } catch {
            // Fall back to local-only Live Activity when APNs push entitlement is unavailable
            // (for example on iOS Simulator or unsigned local builds).
            do {
                _ = try Activity.request(
                    attributes: attributes,
                    content: content,
                    pushType: nil
                )
                lastStartedAt = Date()
                isActivityActive = true
            } catch {
                isActivityActive = !Activity<DuomuActivityAttributes>.activities.isEmpty
            }
        }
    }

    private func observeUpdateToken(for activity: Activity<DuomuActivityAttributes>) {
        updateTokenTask?.cancel()
        updateTokenTask = Task { [weak self] in
            let actId = activity.id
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
    }
    #endif
}
