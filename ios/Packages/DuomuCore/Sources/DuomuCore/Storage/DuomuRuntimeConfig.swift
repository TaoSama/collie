import Foundation

/// Reads parameterized Bundle ID, App Group ID, and Keychain Access Group from Info.plist
/// so changing `DUOMU_BUNDLE_ID` in `Config/Local.xcconfig` propagates cleanly to App + Widgets.
public enum DuomuRuntimeConfig {
    public static let defaultBundleID = "site.taoai.duomu"

    public static var appGroupID: String {
        if let value = Bundle.main.object(forInfoDictionaryKey: "DuomuAppGroupID") as? String,
           !value.isEmpty, !value.contains("$(") {
            return value
        }
        return "group.\(defaultBundleID)"
    }

    public static var keychainAccessGroup: String? {
        if let value = Bundle.main.object(forInfoDictionaryKey: "DuomuKeychainGroup") as? String,
           !value.isEmpty, !value.contains("$(") {
            return value
        }
        return nil
    }

    public static var mainBundleID: String {
        if let value = Bundle.main.object(forInfoDictionaryKey: "DuomuMainBundleID") as? String,
           !value.isEmpty, !value.contains("$(") {
            return value
        }
        if let id = Bundle.main.bundleIdentifier, !id.isEmpty {
            if id.hasSuffix(".widgets") {
                return String(id.dropLast(".widgets".count))
            }
            return id
        }
        return defaultBundleID
    }
}
