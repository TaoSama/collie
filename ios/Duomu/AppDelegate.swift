import UIKit
import UserNotifications
import DuomuCore

extension Notification.Name {
    static let duomuDidReceiveAPNsDeviceToken = Notification.Name("duomu.apns.deviceToken")
    static let duomuDidReceiveRemoteRoute = Notification.Name("duomu.apns.route")
    static let duomuDidReceiveRemoteRefresh = Notification.Name("duomu.apns.refresh")
}

final class AppDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate {
    func application(
        _ application: UIApplication,
        didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil
    ) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        return true
    }

    func application(
        _ application: UIApplication,
        didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data
    ) {
        let hex = deviceToken.hexTokenString
        NotificationCenter.default.post(
            name: .duomuDidReceiveAPNsDeviceToken,
            object: nil,
            userInfo: ["token": hex]
        )
    }

    func application(
        _ application: UIApplication,
        didFailToRegisterForRemoteNotificationsWithError error: Error
    ) {
        // Registration may fail on Simulator or before push entitlements are provisioned;
        // foreground SSE + BGAppRefresh continue working seamlessly.
    }

    func application(
        _ application: UIApplication,
        didReceiveRemoteNotification userInfo: [AnyHashable: Any],
        fetchCompletionHandler completionHandler: @escaping (UIBackgroundFetchResult) -> Void
    ) {
        NotificationCenter.default.post(name: .duomuDidReceiveRemoteRefresh, object: nil, userInfo: userInfo)
        completionHandler(.newData)
    }

    func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification
    ) async -> UNNotificationPresentationOptions {
        [.banner, .sound, .badge]
    }

    func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse
    ) async {
        let userInfo = response.notification.request.content.userInfo
        // Match Hub APNs payload (`root["duomu"] = {hash, decision_id, pane_id}`) and top-level fallbacks.
        let duomuDict = userInfo["duomu"] as? [AnyHashable: Any]
        let rawRoute: String? =
            (duomuDict?["hash"] as? String) ??
            (duomuDict?["decision_id"] as? String).flatMap { DuomuRoutes.decision($0) } ??
            (duomuDict?["pane_id"] as? String).flatMap { DuomuRoutes.paneDecision($0) } ??
            (userInfo["hash"] as? String) ??
            (userInfo["route"] as? String)

        if let rawRoute, DuomuRoutes.isValid(rawRoute) {
            NotificationCenter.default.post(
                name: .duomuDidReceiveRemoteRoute,
                object: nil,
                userInfo: ["route": rawRoute]
            )
        }
    }
}
